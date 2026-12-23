// Command agent-one is the SDK's command line tool: list agents and sessions,
// create and run sessions for any agent, and serve the ACP stdio bridge.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"github.com/lmy375/agent-web/agent-one"
	"github.com/lmy375/agent-web/agent-one/acp"
	"github.com/lmy375/agent-web/agent-one/protocol"
)

func main() {
	os.Exit(run(os.Args[1:], os.Stdin, os.Stdout, os.Stderr))
}

func run(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		printUsage(stdout)
		return 0
	}
	switch args[0] {
	case "help", "-h", "--help":
		printUsage(stdout)
		return 0
	case "version":
		fmt.Fprintln(stdout, agentone.Version)
		return 0
	case "agents":
		return runAgents(args[1:], stdout, stderr)
	case "sessions", "list":
		return runSessions(args[1:], stdout, stderr)
	case "show":
		return runShow(args[1:], stdout, stderr)
	case "new":
		return runNew(args[1:], stdin, stdout, stderr)
	case "acp":
		return runACP(args[1:], stdin, stdout, stderr)
	default:
		fmt.Fprintf(stderr, "unknown command %q\n", args[0])
		printUsage(stderr)
		return 2
	}
}

func printUsage(w io.Writer) {
	fmt.Fprint(w, `agent-one is the unified SDK command line tool for coding agents.

Usage:
  agent-one agents [--json]
  agent-one sessions [--json] [--limit N]
  agent-one show <thread-id> [--json]
  agent-one new --agent KIND [--cwd DIR] [--model MODEL] [--set k=v]... [--prompt TEXT] [--json]
  agent-one acp [--agent KIND]
  agent-one version

Environment (AGENT_WEB_ prefix):
  DATA_DIR, ROOT_DIR, AGENTS, IDLE_TIMEOUT_S,
  CLAUDE_PATH, CODEX_PATH, OPENCODE_PATH, PI_PATH, DSH_PATH, DOUBAO_PATH, WORKBUDDY_PATH,
  CLAUDE_OAUTH_TOKEN
`)
}

func newFlagSet(name string, stderr io.Writer) *flag.FlagSet {
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	fs.SetOutput(stderr)
	return fs
}

func parseFlags(fs *flag.FlagSet, args []string) (bool, int) {
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return false, 0
		}
		return false, 2
	}
	return true, 0
}

// parseFlagsAndPositionals accepts flags before or after positional arguments,
// matching the usage examples printed by the CLI.
func parseFlagsAndPositionals(fs *flag.FlagSet, args []string) ([]string, error) {
	flagArgs := make([]string, 0, len(args))
	var positionals []string
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == "--" {
			positionals = append(positionals, args[i+1:]...)
			break
		}
		if !strings.HasPrefix(arg, "-") || arg == "-" {
			positionals = append(positionals, arg)
			continue
		}
		flagArgs = append(flagArgs, arg)
		if strings.Contains(arg, "=") {
			continue
		}
		name := strings.TrimLeft(arg, "-")
		f := fs.Lookup(name)
		if f == nil {
			continue
		}
		if bf, ok := f.Value.(interface{ IsBoolFlag() bool }); ok && bf.IsBoolFlag() {
			continue
		}
		if i+1 < len(args) {
			i++
			flagArgs = append(flagArgs, args[i])
		}
	}
	return positionals, fs.Parse(flagArgs)
}

func signalContext() (context.Context, context.CancelFunc) {
	return signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
}

func runAgents(args []string, stdout, stderr io.Writer) int {
	fs := newFlagSet("agents", stderr)
	common := addCommonFlags(fs)
	jsonOut := fs.Bool("json", false, "print JSON")
	if ok, code := parseFlags(fs, args); !ok {
		return code
	}
	ctx, cancel := signalContext()
	defer cancel()
	svc, err := common.open()
	if err != nil {
		fmt.Fprintf(stderr, "error: %v\n", err)
		return 1
	}
	defer svc.Close()
	descriptors := svc.DescribeAgents(ctx)
	if *jsonOut {
		return writeJSON(stdout, stderr, descriptors)
	}
	table := newTable(stdout)
	fmt.Fprintln(table, "KIND\tLABEL\tSTATUS\tDETAIL")
	for _, desc := range descriptors {
		status := "available"
		detail := ""
		if desc.Runtime.UnavailableReason != nil {
			status = "unavailable"
			detail = *desc.Runtime.UnavailableReason
		}
		fmt.Fprintf(table, "%s\t%s\t%s\t%s\n", desc.Kind, desc.Label, status, detail)
	}
	table.Flush()
	return 0
}

func writeJSON(stdout, stderr io.Writer, value any) int {
	encoder := json.NewEncoder(stdout)
	encoder.SetIndent("", "  ")
	if err := encoder.Encode(value); err != nil {
		fmt.Fprintf(stderr, "error: %v\n", err)
		return 1
	}
	return 0
}

func runACP(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	fs := newFlagSet("acp", stderr)
	common := addCommonFlags(fs)
	agent := fs.String("agent", "", "default agent kind for new sessions")
	if ok, code := parseFlags(fs, args); !ok {
		return code
	}
	ctx, cancel := signalContext()
	defer cancel()
	svc, err := common.open()
	if err != nil {
		fmt.Fprintf(stderr, "error: %v\n", err)
		return 1
	}
	defer svc.Close()
	err = acp.Serve(ctx, svc, acp.Options{DefaultAgent: protocol.AgentKind(*agent), Version: agentone.Version}, stdin, stdout)
	if err != nil {
		fmt.Fprintf(stderr, "acp: %v\n", err)
		return 1
	}
	return 0
}
