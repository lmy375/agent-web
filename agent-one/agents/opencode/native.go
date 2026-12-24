package opencode

import (
	"context"
	"net/http"
	"strings"
	"time"

	"github.com/lmy375/agent-web/agent-one/agents/harness"
	"github.com/lmy375/agent-web/agent-one/chat"
	"github.com/lmy375/agent-web/agent-one/protocol"
)

type opencodeSession struct {
	ID        string  `json:"id"`
	Directory string  `json:"directory"`
	Title     string  `json:"title"`
	ParentID  *string `json:"parentID"`
	Time      struct {
		Created int64 `json:"created"`
		Updated int64 `json:"updated"`
	} `json:"time"`
}

// NativeSessions lists every session the OpenCode server knows about across
// its projects, since /session without a directory is the whole store.
// Sub-sessions belong inside their parent conversation, so they are skipped.
func (b *Backend) NativeSessions(ctx context.Context) ([]chat.NativeSession, error) {
	if !harness.OnPath(b.opts.Bin) {
		return nil, nil
	}
	server, err := b.ensureServer(ctx)
	if err != nil {
		return nil, err
	}
	var list []opencodeSession
	if err := server.request(ctx, http.MethodGet, "/session", "", nil, &list); err != nil {
		return nil, err
	}
	sessions := make([]chat.NativeSession, 0, len(list))
	for _, session := range list {
		if session.ID == "" || session.Directory == "" {
			continue
		}
		if session.ParentID != nil && *session.ParentID != "" {
			continue
		}
		var titlePtr *string
		if title := strings.TrimSpace(session.Title); title != "" {
			titlePtr = &title
		}
		created := time.Time{}
		if session.Time.Created > 0 {
			created = time.UnixMilli(session.Time.Created).UTC()
		}
		updated := time.Time{}
		if session.Time.Updated > 0 {
			updated = time.UnixMilli(session.Time.Updated).UTC()
		}
		sessions = append(sessions, chat.NativeSession{
			NativeID:  session.ID,
			ThreadID:  string(protocol.KindOpenCode) + ":" + session.ID,
			Cwd:       session.Directory,
			Title:     titlePtr,
			CreatedAt: created,
			UpdatedAt: updated,
		})
	}
	return sessions, nil
}
