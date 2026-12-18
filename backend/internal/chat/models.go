package chat

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/lmy375/agent-web/backend/internal/protocol"
)

// FetchModels lists what an OpenAI-compatible endpoint offers at its /models
// route, which is the list the settings page puts in its model picker. The
// request runs from the server because the browser is not allowed to call an
// arbitrary model host directly.
func (s *Service) FetchModels(ctx context.Context, cfg protocol.ModelConfig) ([]protocol.ModelOption, error) {
	cfg = cfg.Clean()
	if cfg.BaseURL == "" {
		return nil, protocol.Errorf(protocol.CodeBadRequest, "a model base URL is required")
	}
	if !protocol.ValidBaseURL(cfg.BaseURL) {
		return nil, protocol.Errorf(protocol.CodeBadRequest, "model base URL must be an http(s) URL")
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, cfg.BaseURL+"/models", nil)
	if err != nil {
		return nil, protocol.Errorf(protocol.CodeBadRequest, "cannot build a model list request: %v", err)
	}
	request.Header.Set("Accept", "application/json")
	if cfg.APIKey != "" {
		request.Header.Set("Authorization", "Bearer "+cfg.APIKey)
	}

	client := &http.Client{Timeout: 30 * time.Second}
	response, err := client.Do(request)
	if err != nil {
		return nil, protocol.Errorf(protocol.CodeModelFetchFailed, "cannot reach the model endpoint: %v", err)
	}
	defer response.Body.Close()
	body, err := io.ReadAll(io.LimitReader(response.Body, 8<<20))
	if err != nil {
		return nil, protocol.Errorf(protocol.CodeModelFetchFailed, "cannot read the model list: %v", err)
	}
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		detail := strings.TrimSpace(string(body))
		if runes := []rune(detail); len(runes) > 200 {
			detail = string(runes[:200]) + "…"
		}
		if detail == "" {
			return nil, protocol.Errorf(protocol.CodeModelFetchFailed, "model endpoint returned %s", response.Status)
		}
		return nil, protocol.Errorf(protocol.CodeModelFetchFailed, "model endpoint returned %s: %s", response.Status, detail)
	}

	var listed struct {
		Data []struct {
			ID      string `json:"id"`
			OwnedBy string `json:"owned_by"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &listed); err != nil {
		return nil, protocol.Errorf(protocol.CodeModelFetchFailed, "model endpoint did not return an OpenAI-compatible model list: %v", err)
	}
	options := make([]protocol.ModelOption, 0, len(listed.Data))
	seen := map[string]bool{}
	for _, entry := range listed.Data {
		id := strings.TrimSpace(entry.ID)
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		option := protocol.ModelOption{ID: id, Label: id}
		if owner := strings.TrimSpace(entry.OwnedBy); owner != "" {
			option.Description = &owner
		}
		options = append(options, option)
	}
	return options, nil
}
