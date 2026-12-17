// Package harness holds the subprocess plumbing shared by the stdio
// harnesses: spawning the child, reading newline-delimited JSON, matching
// responses to requests by id, keeping the tail of stderr and stopping with a
// grace period.
package harness

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"sync"
	"sync/atomic"
	"time"
)

const (
	defaultMaxLineBytes = 32 << 20
	stderrTailLimit     = 8 << 10
	stopGracePeriod     = 3 * time.Second
)

// ErrGone is returned when the process has exited and cannot take input.
var ErrGone = errors.New("the agent process is gone")

// Spec describes the child process to start.
type Spec struct {
	// Name is how the process is called in error messages, such as
	// "claude process" or "codex app-server".
	Name         string
	Bin          string
	Args         []string
	Cwd          string
	Env          []string
	MaxLineBytes int
}

// Handlers are what the owning adapter plugs into a process. OnLine receives
// each non-empty stdout line as its own copy and runs on the reader goroutine,
// one line at a time; OnExit fires once after the process is gone for any
// reason.
type Handlers struct {
	OnLine func(p *Process, line json.RawMessage)
	OnExit func(err error)
}

// Process is one child process speaking newline-delimited JSON on stdio.
type Process struct {
	name   string
	cmd    *exec.Cmd
	stdin  io.WriteCloser
	stderr *tail

	writeMu sync.Mutex
	counter atomic.Uint64

	pendingMu sync.Mutex
	pending   map[string]chan reply

	closed atomic.Bool
	done   chan struct{}
}

type reply struct {
	data json.RawMessage
	err  string
}

// New wraps an existing stdin stream without spawning a child, which is what
// tests use to feed responses through Resolve.
func New(stdin io.WriteCloser) *Process {
	return &Process{stdin: stdin, pending: map[string]chan reply{}, done: make(chan struct{})}
}

// Start launches the child described by spec.
func Start(spec Spec, h Handlers) (*Process, error) {
	cmd := exec.Command(spec.Bin, spec.Args...)
	cmd.Dir = spec.Cwd
	cmd.Env = append(os.Environ(), spec.Env...)

	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	stderrPipe, err := cmd.StderrPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("cannot start %s: %w", spec.Bin, err)
	}

	maxLine := spec.MaxLineBytes
	if maxLine == 0 {
		maxLine = defaultMaxLineBytes
	}
	p := New(stdin)
	p.name = spec.Name
	if p.name == "" {
		p.name = "agent process"
	}
	p.cmd = cmd
	p.stderr = newTail(stderrTailLimit)
	go p.drainStderr(stderrPipe)
	go p.readLoop(stdout, maxLine, h)
	return p, nil
}

func (p *Process) drainStderr(r io.Reader) {
	scanner := bufio.NewScanner(r)
	scanner.Buffer(make([]byte, 4096), 1<<20)
	for scanner.Scan() {
		p.stderr.write(scanner.Text())
	}
}

// readLoop owns the process lifetime: it ends when stdout closes, and then
// reaps the child and unblocks everyone waiting on a response.
func (p *Process) readLoop(stdout io.Reader, maxLine int, h Handlers) {
	scanner := bufio.NewScanner(stdout)
	scanner.Buffer(make([]byte, 64<<10), maxLine)
	for scanner.Scan() {
		line := scanner.Bytes()
		if len(line) == 0 {
			continue
		}
		// The scanner reuses its buffer, so the handler gets its own copy.
		raw := make(json.RawMessage, len(line))
		copy(raw, line)
		h.OnLine(p, raw)
	}

	err := p.cmd.Wait()
	if scanErr := scanner.Err(); scanErr != nil && err == nil {
		err = scanErr
	}
	if err != nil && p.stderr.text() != "" {
		err = fmt.Errorf("%w: %s", err, p.stderr.text())
	}
	p.closed.Store(true)
	close(p.done)
	p.failPending(err)
	h.OnExit(err)
}

// failPending unblocks everyone waiting on a response the dead process will
// never send, and hands each of them the reason it died.
func (p *Process) failPending(cause error) {
	reason := "the " + p.name + " exited"
	if cause != nil {
		reason += ": " + cause.Error()
	}
	p.pendingMu.Lock()
	defer p.pendingMu.Unlock()
	for id, waiter := range p.pending {
		waiter <- reply{err: reason}
		delete(p.pending, id)
	}
}

// Send writes one JSON line to the process, such as a command or a reply.
func (p *Process) Send(v any) error {
	if p.closed.Load() {
		return ErrGone
	}
	raw, err := json.Marshal(v)
	if err != nil {
		return err
	}
	p.writeMu.Lock()
	defer p.writeMu.Unlock()
	if _, err := p.stdin.Write(append(raw, '\n')); err != nil {
		return fmt.Errorf("%w: %v", ErrGone, err)
	}
	return nil
}

// Request sends a payload built around a fresh id and waits for the response
// that names the same id. The build function decides how the id is spelled in
// the wire frame.
func (p *Process) Request(ctx context.Context, timeout time.Duration, build func(id string) any) (json.RawMessage, error) {
	id := fmt.Sprintf("req_%d", p.counter.Add(1))
	waiter := make(chan reply, 1)
	p.pendingMu.Lock()
	p.pending[id] = waiter
	p.pendingMu.Unlock()
	defer p.forget(id)

	if err := p.Send(build(id)); err != nil {
		return nil, err
	}

	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case r := <-waiter:
		if r.err != "" {
			return nil, errors.New(r.err)
		}
		return r.data, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-timer.C:
		return nil, fmt.Errorf("request timed out after %s", timeout)
	}
}

func (p *Process) forget(id string) {
	p.pendingMu.Lock()
	delete(p.pending, id)
	p.pendingMu.Unlock()
}

// Resolve hands one response to the request waiting on id. A non-empty failure
// reaches the caller as the request's error.
func (p *Process) Resolve(id string, data json.RawMessage, failure string) {
	p.pendingMu.Lock()
	waiter, ok := p.pending[id]
	delete(p.pending, id)
	p.pendingMu.Unlock()
	if ok {
		waiter <- reply{data: data, err: failure}
	}
}

// Stop closes stdin, which is how the harnesses are asked to exit, and kills
// the child if it has not gone after the grace period.
func (p *Process) Stop() {
	_ = p.stdin.Close()
	if p.cmd == nil {
		return
	}
	select {
	case <-p.done:
	case <-time.After(stopGracePeriod):
		_ = p.cmd.Process.Kill()
		<-p.done
	}
}

// tail keeps the end of stderr so a crash can say why.
type tail struct {
	mu    sync.Mutex
	limit int
	buf   string
}

func newTail(limit int) *tail { return &tail{limit: limit} }

func (t *tail) write(line string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.buf += line + "\n"
	if len(t.buf) > t.limit {
		t.buf = t.buf[len(t.buf)-t.limit:]
	}
}

func (t *tail) text() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.buf
}
