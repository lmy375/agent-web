package server

import (
	"net/http"

	"github.com/lmy375/agent-web/agent-one/chat"
	"github.com/lmy375/agent-web/agent-one/protocol"
)

type gitInfo struct {
	Branch string `json:"branch"`
}

// gitBranch reports the branch checked out in dir, or "" when dir is not a
// git working tree. A missing git binary is treated the same as a non-repo:
// branch display is optional metadata and should not fail the composer.
func (s *Server) gitBranch(w http.ResponseWriter, r *http.Request) {
	path, ok := s.queryPath(w, r)
	if !ok {
		return
	}
	branch, err := chat.BranchAt(r.Context(), path)
	if err != nil {
		protocol.WriteError(w, protocol.Errorf(protocol.CodeInternal, "git branch: %v", err))
		return
	}
	writeJSON(w, http.StatusOK, gitInfo{Branch: branch})
}
