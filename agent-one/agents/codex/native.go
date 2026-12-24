package codex

import (
	"context"
	"strings"
	"time"

	"github.com/lmy375/agent-web/agent-one/agents/harness"
	"github.com/lmy375/agent-web/agent-one/chat"
	"github.com/lmy375/agent-web/agent-one/protocol"
)

// codexThread is the subset of an app-server thread/list entry the directory
// uses.
type codexThread struct {
	ID             string  `json:"id"`
	Name           *string `json:"name"`
	Preview        string  `json:"preview"`
	Cwd            string  `json:"cwd"`
	CreatedAt      int64   `json:"createdAt"`
	UpdatedAt      int64   `json:"updatedAt"`
	Ephemeral      bool    `json:"ephemeral"`
	ParentThreadID *string `json:"parentThreadId"`
}

// NativeSessions lists every conversation the app-server knows about,
// including ones started in the terminal or the desktop app. Sub-agent threads
// and ephemeral ones are left out because neither is a directory row of its
// own.
func (b *Backend) NativeSessions(ctx context.Context) ([]chat.NativeSession, error) {
	if !harness.OnPath(b.opts.Bin) {
		return nil, nil
	}
	server, err := b.ensureServer(ctx)
	if err != nil {
		return nil, err
	}
	sessions := []chat.NativeSession{}
	cursor := ""
	for {
		// An empty provider list means every provider: omitting it (or naming
		// one) would hide sessions created under the owner's other providers
		// whenever the workspace model override is active.
		params := map[string]any{"limit": 100, "modelProviders": []string{}}
		if cursor != "" {
			params["cursor"] = cursor
		}
		var page struct {
			Data       []codexThread `json:"data"`
			NextCursor *string       `json:"nextCursor"`
		}
		if err := server.call(ctx, "thread/list", params, &page); err != nil {
			return nil, err
		}
		for _, thread := range page.Data {
			if thread.ID == "" || thread.Cwd == "" || thread.Ephemeral {
				continue
			}
			if thread.ParentThreadID != nil && *thread.ParentThreadID != "" {
				continue
			}
			title := ""
			if thread.Name != nil {
				title = strings.TrimSpace(*thread.Name)
			}
			if title == "" {
				title = chat.TitleFrom(thread.Preview)
			}
			var titlePtr *string
			if title != "" {
				titlePtr = &title
			}
			sessions = append(sessions, chat.NativeSession{
				NativeID:  thread.ID,
				ThreadID:  string(protocol.KindCodex) + ":" + thread.ID,
				Cwd:       thread.Cwd,
				Title:     titlePtr,
				CreatedAt: time.Unix(thread.CreatedAt, 0).UTC(),
				UpdatedAt: time.Unix(thread.UpdatedAt, 0).UTC(),
			})
		}
		if page.NextCursor == nil || *page.NextCursor == "" || *page.NextCursor == cursor {
			break
		}
		cursor = *page.NextCursor
	}
	return sessions, nil
}
