package harness

import (
	"context"
	"os"
	"os/exec"
	"sync"
	"time"

	"github.com/lmy375/agent-web/backend/internal/protocol"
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
