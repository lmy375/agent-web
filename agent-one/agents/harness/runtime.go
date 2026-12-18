package harness

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"time"

	"github.com/lmy375/agent-web/agent-one/protocol"
)

// RuntimeTTL is how long a successful probe answer is reused. Model and
// command lists only change when the owner edits settings or installs a plugin.
const RuntimeTTL = 2 * time.Minute

// RuntimeCache holds the last probe of a harness CLI. A failed probe is retried
// on the next call rather than cached, so installing the CLI or fixing a login
// shows up immediately.
type RuntimeCache struct {
	mu   sync.Mutex
	info protocol.AgentRuntimeInfo
	at   time.Time
	// key names what the probe was run with, so a changed model configuration
	// is probed again instead of waiting out the TTL.
	key string
}

func (c *RuntimeCache) Get(key string, ctx context.Context, probe func(context.Context) protocol.AgentRuntimeInfo) protocol.AgentRuntimeInfo {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.key == key && c.info.UnavailableReason == nil && !c.at.IsZero() && time.Since(c.at) < RuntimeTTL {
		return c.info
	}
	c.info = probe(ctx)
	c.at = time.Now()
	c.key = key
	return c.info
}

// Cached probes cfg when the cache misses, keyed by the model configuration
// the probe depends on.
func (c *RuntimeCache) Cached(ctx context.Context, cfg protocol.ModelConfig, probe func(context.Context, protocol.ModelConfig) protocol.AgentRuntimeInfo) protocol.AgentRuntimeInfo {
	return c.Get(cfg.Fingerprint(), ctx, func(ctx context.Context) protocol.AgentRuntimeInfo { return probe(ctx, cfg) })
}

// Info is the empty probe answer every backend starts from: every list is
// allocated so JSON carries [] instead of null, with the caller's defaults.
func Info(defaultCwd string, defaults protocol.ThreadOptions, groups []protocol.OptionGroup) protocol.AgentRuntimeInfo {
	if defaults.Settings == nil {
		defaults.Settings = map[string]string{}
	}
	return protocol.AgentRuntimeInfo{
		DefaultCwd: defaultCwd,
		Defaults:   defaults,
		Models:     []protocol.ModelOption{},
		Groups:     append([]protocol.OptionGroup{}, groups...),
		Commands:   []protocol.SlashCommandInfo{},
	}
}

// Unavailable marks a probe answer with the reason it could not run.
func Unavailable(info protocol.AgentRuntimeInfo, reason string) protocol.AgentRuntimeInfo {
	info.UnavailableReason = protocol.Ptr(reason)
	return info
}

// OnPath reports whether bin can be found on PATH.
func OnPath(bin string) bool {
	_, err := exec.LookPath(bin)
	return err == nil
}

// DefaultCwd is where a thread runs when the configured directory is missing.
func DefaultCwd(configured string) string {
	if stat, err := os.Stat(configured); err == nil && stat.IsDir() {
		return configured
	}
	return os.TempDir()
}

// WriteFileAtomic replaces path through a temporary file in the same
// directory, so a concurrent reader never sees a partial file.
func WriteFileAtomic(path string, data []byte, perm os.FileMode) (err error) {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	file, err := os.CreateTemp(dir, filepath.Base(path)+".*")
	if err != nil {
		return err
	}
	temp := file.Name()
	defer func() {
		if err != nil {
			_ = os.Remove(temp)
		}
	}()
	if _, err = file.Write(data); err != nil {
		_ = file.Close()
		return err
	}
	if err = file.Chmod(perm); err != nil {
		_ = file.Close()
		return err
	}
	if err = file.Close(); err != nil {
		return err
	}
	return os.Rename(temp, path)
}
