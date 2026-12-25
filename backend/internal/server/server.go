// Package server is the HTTP shell: routing, the single-user gate, the SSE
// streams, and the static frontend. It knows the protocol and the chat service,
// and nothing at all about any agent harness.
package server

import (
	"bytes"
	"encoding/json"
	"io/fs"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/lmy375/agent-web/agent-one/chat"
	"github.com/lmy375/agent-web/agent-one/fsx"
	"github.com/lmy375/agent-web/agent-one/protocol"
	"github.com/lmy375/agent-web/backend/internal/config"
	"github.com/lmy375/agent-web/backend/internal/webui"
)

type Server struct {
	cfg     config.Config
	svc     *chat.Service
	auth    *Authenticator
	system  *systemCollector
	handler http.Handler
}

func New(cfg config.Config, svc *chat.Service) *Server {
	s := &Server{cfg: cfg, svc: svc, auth: NewAuthenticator(cfg.Password, cfg.DataDir, cfg.AuthTTLS), system: &systemCollector{}}
	s.handler = s.routes()
	return s
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) { s.handler.ServeHTTP(w, r) }

func (s *Server) routes() http.Handler {
	api := http.NewServeMux()
	// Public: the login page has to be able to load and submit.
	api.HandleFunc("GET /api/auth/status", s.authStatus)
	api.HandleFunc("POST /api/auth/login", s.login)
	api.HandleFunc("POST /api/auth/logout", s.logout)

	api.HandleFunc("GET /api/config", s.getConfig)
	api.HandleFunc("GET /api/settings", s.getSettings)
	api.HandleFunc("PUT /api/settings", s.putSettings)
	api.HandleFunc("POST /api/models/fetch", s.fetchModels)
	api.HandleFunc("GET /api/agents", s.listAgents)
	api.HandleFunc("GET /api/system", s.systemInfo)
	api.HandleFunc("GET /api/fs/dirs", s.listDirs)
	api.HandleFunc("GET /api/git", s.gitBranch)
	api.HandleFunc("GET /api/events", s.directoryEvents)

	api.HandleFunc("GET /api/files/tree", s.listFiles)
	api.HandleFunc("GET /api/files/content", s.readFile)
	api.HandleFunc("PUT /api/files/content", s.writeFile)
	api.HandleFunc("POST /api/files/folder", s.createFolder)
	api.HandleFunc("DELETE /api/files", s.deleteFile)
	api.HandleFunc("POST /api/files/upload", s.uploadFile)
	api.HandleFunc("GET /api/files/download", s.downloadFile)
	api.HandleFunc("GET /api/files/preview/{path...}", s.previewFile)
	api.HandleFunc("GET /api/browser/probe", s.probeBrowser)

	api.HandleFunc("POST /api/index/sync", s.syncThreadIndex)
	api.HandleFunc("GET /api/index/directories", s.listDirectories)
	api.HandleFunc("GET /api/index/worktrees", s.listWorktrees)
	api.HandleFunc("GET /api/index/threads", s.listIndexedThreads)
	api.HandleFunc("GET /api/index/waiting", s.listWaitingThreads)

	api.HandleFunc("GET /api/threads", s.listThreads)
	api.HandleFunc("POST /api/threads", s.createThread)
	api.HandleFunc("GET /api/threads/{id}", s.getThread)
	api.HandleFunc("PATCH /api/threads/{id}", s.updateThread)
	api.HandleFunc("DELETE /api/threads/{id}", s.deleteThread)
	api.HandleFunc("GET /api/threads/{id}/messages", s.transcript)
	api.HandleFunc("GET /api/threads/{id}/events", s.threadEvents)
	api.HandleFunc("POST /api/threads/{id}/input", s.postInput)
	api.HandleFunc("GET /api/threads/{id}/files/search", s.searchFiles)

	root := http.NewServeMux()
	root.Handle("/api/", s.guard(api))
	root.Handle("/ws/terminal", s.guard(http.HandlerFunc(s.terminalSocket)))
	root.Handle("/", s.static())
	return root
}

// guard applies the cookie gate and the Origin check to everything under /api
// except the auth endpoints themselves.
func (s *Server) guard(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !OriginAllowed(r, s.cfg.AllowedOrigins, s.cfg.IsLoopback()) {
			protocol.WriteError(w, protocol.Errorf(protocol.CodeUnauthorized, "origin not allowed"))
			return
		}
		if !strings.HasPrefix(r.URL.Path, "/api/auth/") && !s.auth.SignedIn(r) {
			protocol.WriteError(w, protocol.Errorf(protocol.CodeUnauthorized, "sign in first"))
			return
		}
		next.ServeHTTP(w, r)
	})
}

// static serves the built frontend, falling back to index.html so the client
// router owns every non-/api path. It stays public: the login page loads from it.
// An explicit StaticDir wins; otherwise the repo's built copy on disk if
// present; otherwise the copy embedded in the binary, so `go run ...@latest`
// needs no build.
func (s *Server) static() http.Handler {
	if s.cfg.StaticDir != "" {
		return spaHandler(os.DirFS(s.cfg.StaticDir))
	}
	return spaHandler(webui.Dist())
}

func spaHandler(dist fs.FS) http.Handler {
	files := http.FileServerFS(dist)
	index, err := fs.ReadFile(dist, "index.html")
	if err != nil {
		// The embed pattern matches at least a placeholder, so this is only
		// reachable through a hand-built fs.FS without an index.
		return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			http.Error(w, "frontend not built", http.StatusNotFound)
		})
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		name := strings.TrimPrefix(path.Clean("/"+r.URL.Path), "/")
		if name != "" {
			if info, err := fs.Stat(dist, name); err == nil && !info.IsDir() {
				files.ServeHTTP(w, r)
				return
			}
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		http.ServeContent(w, r, "index.html", time.Time{}, bytes.NewReader(index))
	})
}

// --- helpers ---

func writeJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}

func readJSON(r *http.Request, into any) error {
	// A prompt carries inline base64 images, so the cap is generous but finite.
	r.Body = http.MaxBytesReader(nil, r.Body, 64<<20)
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(into); err != nil {
		return protocol.Errorf(protocol.CodeBadRequest, "malformed body: %v", err)
	}
	return nil
}

// decodeJSON reads the request body, answering the client itself on failure.
func decodeJSON[T any](w http.ResponseWriter, r *http.Request) (T, bool) {
	var body T
	if err := readJSON(r, &body); err != nil {
		protocol.WriteError(w, err)
		return body, false
	}
	return body, true
}

// writeResult answers the client: errors go through protocol.WriteError, a
// zero body is a bare status, and anything else is encoded as JSON.
func writeResult(w http.ResponseWriter, status int, body any, err error) {
	if err != nil {
		protocol.WriteError(w, err)
		return
	}
	if body == nil {
		w.WriteHeader(status)
		return
	}
	writeJSON(w, status, body)
}

func intParam(r *http.Request, name string, fallback, min, max int) int {
	value, err := strconv.Atoi(r.URL.Query().Get(name))
	if err != nil {
		return fallback
	}
	return clamp(value, min, max)
}

func clamp(value, min, max int) int {
	if value < min {
		return min
	}
	if value > max {
		return max
	}
	return value
}

// --- auth ---

type loginRequest struct {
	Password string `json:"password"`
}

type authStatusResponse struct {
	PasswordRequired bool `json:"password_required"`
	SignedIn         bool `json:"signed_in"`
}

func (s *Server) authStatus(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, authStatusResponse{s.auth.Enabled, s.auth.SignedIn(r)})
}

func (s *Server) login(w http.ResponseWriter, r *http.Request) {
	body, ok := decodeJSON[loginRequest](w, r)
	if !ok {
		return
	}
	if !s.auth.Enabled {
		writeJSON(w, http.StatusOK, authStatusResponse{false, true})
		return
	}
	ip := ClientIP(r)
	if wait := s.auth.RetryAfter(ip); wait > 0 {
		w.Header().Set("Retry-After", strconv.Itoa(wait))
		protocol.WriteError(w, protocol.Errorf(protocol.CodeUnauthorized, "too many attempts; retry in %ds", wait))
		return
	}
	if !s.auth.VerifyPassword(body.Password) {
		s.auth.RecordFailure(ip)
		protocol.WriteError(w, protocol.Errorf(protocol.CodeUnauthorized, "wrong password"))
		return
	}
	s.auth.ResetFailures(ip)
	s.auth.SetCookie(w, r, s.cfg.CookieSecure)
	writeJSON(w, http.StatusOK, authStatusResponse{true, true})
}

func (s *Server) logout(w http.ResponseWriter, _ *http.Request) {
	s.auth.ClearCookie(w)
	writeJSON(w, http.StatusOK, authStatusResponse{s.auth.Enabled, false})
}

// --- config, agents, filesystem ---

type configResponse struct {
	RootDir string `json:"root_dir"`
	HomeDir string `json:"home_dir"`
}

func (s *Server) getConfig(w http.ResponseWriter, _ *http.Request) {
	home, _ := os.UserHomeDir()
	writeJSON(w, http.StatusOK, configResponse{RootDir: s.cfg.RootDir, HomeDir: home})
}

func (s *Server) getSettings(w http.ResponseWriter, _ *http.Request) {
	settings, err := s.svc.Settings()
	writeResult(w, http.StatusOK, settings, err)
}

// putSettings replaces the whole settings resource, so the client always sends
// both fields and a partial body is a mistake rather than a merge.
func (s *Server) putSettings(w http.ResponseWriter, r *http.Request) {
	settings, ok := decodeJSON[protocol.WorkspaceSettings](w, r)
	if !ok {
		return
	}
	saved, err := s.svc.SaveSettings(settings)
	writeResult(w, http.StatusOK, saved, err)
}

// fetchModels asks the endpoint whose URL and key are in the body for its
// model list, so the settings page can offer it before anything is saved.
func (s *Server) fetchModels(w http.ResponseWriter, r *http.Request) {
	cfg, ok := decodeJSON[protocol.ModelConfig](w, r)
	if !ok {
		return
	}
	models, err := s.svc.FetchModels(r.Context(), cfg)
	writeResult(w, http.StatusOK, models, err)
}

func (s *Server) listAgents(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.svc.DescribeAgents(r.Context()))
}

type dirsResponse struct {
	Path   string      `json:"path"`
	Parent string      `json:"parent"`
	Dirs   []fsx.Entry `json:"dirs"`
}

func (s *Server) listDirs(w http.ResponseWriter, r *http.Request) {
	path := r.URL.Query().Get("path")
	if path == "" {
		path = s.cfg.RootDir
	}
	resolved, err := chat.ValidateCwd(path)
	if err != nil {
		protocol.WriteError(w, err)
		return
	}
	dirs, err := fsx.ListDirs(resolved)
	if err != nil {
		protocol.WriteError(w, protocol.Errorf(protocol.CodeCwdInvalid, "cannot read %s", resolved))
		return
	}
	writeJSON(w, http.StatusOK, dirsResponse{Path: resolved, Parent: filepath.Dir(resolved), Dirs: dirs})
}

// --- threads ---

func (s *Server) syncThreadIndex(w http.ResponseWriter, r *http.Request) {
	result, err := s.svc.SyncIndex(r.Context())
	writeResult(w, http.StatusOK, result, err)
}

func (s *Server) listDirectories(w http.ResponseWriter, r *http.Request) {
	list, err := s.svc.ListDirectories(r.URL.Query().Get("cursor"), intParam(r, "limit", 50, 1, 200))
	writeResult(w, http.StatusOK, list, err)
}

func (s *Server) requiredQueryPath(w http.ResponseWriter, r *http.Request, name string) (string, bool) {
	raw := r.URL.Query().Get(name)
	if raw == "" {
		protocol.WriteError(w, protocol.Errorf(protocol.CodeBadRequest, "%s is required", name))
		return "", false
	}
	path, err := s.requestPath(raw)
	if err != nil {
		protocol.WriteError(w, err)
		return "", false
	}
	return path, true
}

func (s *Server) listWorktrees(w http.ResponseWriter, r *http.Request) {
	directory, ok := s.requiredQueryPath(w, r, "directory")
	if !ok {
		return
	}
	list, err := s.svc.ListWorktrees(directory)
	writeResult(w, http.StatusOK, list, err)
}

func (s *Server) listIndexedThreads(w http.ResponseWriter, r *http.Request) {
	directory, ok := s.requiredQueryPath(w, r, "directory")
	if !ok {
		return
	}
	worktree := ""
	if raw := r.URL.Query().Get("worktree"); raw != "" {
		resolved, err := s.requestPath(raw)
		if err != nil {
			protocol.WriteError(w, err)
			return
		}
		worktree = resolved
	}
	list, err := s.svc.ListIndexedThreads(directory, worktree)
	writeResult(w, http.StatusOK, list, err)
}

func (s *Server) listWaitingThreads(w http.ResponseWriter, _ *http.Request) {
	list, err := s.svc.ListWaitingThreads()
	writeResult(w, http.StatusOK, list, err)
}

func (s *Server) listThreads(w http.ResponseWriter, r *http.Request) {
	list, err := s.svc.ListThreads(r.Context(), r.URL.Query().Get("cursor"), intParam(r, "limit", 50, 1, 200))
	writeResult(w, http.StatusOK, list, err)
}

func (s *Server) createThread(w http.ResponseWriter, r *http.Request) {
	body, ok := decodeJSON[protocol.CreateThreadRequest](w, r)
	if !ok {
		return
	}
	summary, err := s.svc.CreateThread(r.Context(), body)
	writeResult(w, http.StatusCreated, summary, err)
}

func (s *Server) getThread(w http.ResponseWriter, r *http.Request) {
	detail, err := s.svc.GetThread(r.Context(), r.PathValue("id"))
	writeResult(w, http.StatusOK, detail, err)
}

func (s *Server) updateThread(w http.ResponseWriter, r *http.Request) {
	body, ok := decodeJSON[protocol.UpdateThreadRequest](w, r)
	if !ok {
		return
	}
	summary, err := s.svc.UpdateThread(r.Context(), r.PathValue("id"), body)
	writeResult(w, http.StatusOK, summary, err)
}

func (s *Server) deleteThread(w http.ResponseWriter, r *http.Request) {
	writeResult(w, http.StatusNoContent, nil, s.svc.DeleteThread(r.Context(), r.PathValue("id")))
}

func (s *Server) transcript(w http.ResponseWriter, r *http.Request) {
	page, err := s.svc.Transcript(r.Context(), r.PathValue("id"),
		r.URL.Query().Get("before"), intParam(r, "limit", 200, 1, 1000))
	writeResult(w, http.StatusOK, page, err)
}

func (s *Server) postInput(w http.ResponseWriter, r *http.Request) {
	cmd, ok := decodeJSON[protocol.ClientCommand](w, r)
	if !ok {
		return
	}
	writeResult(w, http.StatusNoContent, nil, s.svc.Handle(r.Context(), r.PathValue("id"), cmd))
}

func (s *Server) searchFiles(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query().Get("q")
	if query == "" {
		protocol.WriteError(w, protocol.Errorf(protocol.CodeBadRequest, "q is required"))
		return
	}
	result, err := s.svc.SearchFiles(r.Context(), r.PathValue("id"), query, intParam(r, "limit", 20, 1, 100))
	writeResult(w, http.StatusOK, result, err)
}

// --- streams ---

func (s *Server) threadEvents(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if _, err := s.svc.GetThread(r.Context(), id); err != nil {
		protocol.WriteError(w, err)
		return
	}
	streamEvents(w, r, s.svc.Hub(), id)
}

// directoryEvents is the sidebar's stream: thread_updated and thread_deleted for
// every thread at once, so a browser does not have to poll the directory.
func (s *Server) directoryEvents(w http.ResponseWriter, r *http.Request) {
	streamEvents(w, r, s.svc.Hub(), chat.GlobalStream)
}
