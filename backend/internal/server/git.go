package server

import (
	"errors"
	"net/http"
	"os/exec"
	"strings"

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
	out, err := exec.CommandContext(r.Context(), "git", "-C", path, "symbolic-ref", "--short", "-q", "HEAD").Output()
	if err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) || errors.Is(err, exec.ErrNotFound) {
			writeJSON(w, http.StatusOK, gitInfo{})
			return
		}
		protocol.WriteError(w, protocol.Errorf(protocol.CodeInternal, "git branch: %v", err))
		return
	}
	writeJSON(w, http.StatusOK, gitInfo{Branch: strings.TrimSpace(string(out))})
}
