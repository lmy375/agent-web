package server

import (
	"mime"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/lmy375/agent-web/backend/internal/fsx"
	"github.com/lmy375/agent-web/backend/internal/protocol"
)

const browserProbeTimeout = 10 * time.Second

// Web types are spelled out because the system MIME table is not guaranteed
// to know them, and a module script served as text/plain will not execute.
var previewContentTypes = map[string]string{
	".html": "text/html; charset=utf-8",
	".htm":  "text/html; charset=utf-8",
	".css":  "text/css; charset=utf-8",
	".js":   "text/javascript; charset=utf-8",
	".mjs":  "text/javascript; charset=utf-8",
	".json": "application/json; charset=utf-8",
	".svg":  "image/svg+xml",
	".wasm": "application/wasm",
}

// previewFile serves a local file under the app origin so a page's relative
// links and assets resolve. The response is sandboxed into an opaque origin:
// without that a previewed HTML file could call the authenticated API.
func (s *Server) previewFile(w http.ResponseWriter, r *http.Request) {
	raw := r.PathValue("path")
	if raw == "" {
		protocol.WriteError(w, protocol.Errorf(protocol.CodeFileNotFound, "no file given"))
		return
	}
	if !strings.HasPrefix(raw, "~") {
		raw = "/" + raw
	}
	path, err := fsx.ResolvePath(raw)
	if err != nil {
		protocol.WriteError(w, protocol.Errorf(protocol.CodeBadRequest, "invalid path: %v", err))
		return
	}
	info, err := os.Stat(path)
	if err != nil {
		protocol.WriteError(w, fileError(err, path))
		return
	}
	if info.IsDir() {
		path = filepath.Join(path, "index.html")
		info, err = os.Stat(path)
		if err != nil {
			protocol.WriteError(w, fileError(err, path))
			return
		}
	}
	if !info.Mode().IsRegular() {
		protocol.WriteError(w, protocol.Errorf(protocol.CodeFileInvalid, "%s is not a file", path))
		return
	}
	file, err := os.Open(path)
	if err != nil {
		protocol.WriteError(w, fileError(err, path))
		return
	}
	defer file.Close()

	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Security-Policy", "sandbox allow-scripts allow-forms allow-modals allow-popups allow-downloads")
	if contentType := previewContentType(path); contentType != "" {
		w.Header().Set("Content-Type", contentType)
	}
	http.ServeContent(w, r, filepath.Base(path), info.ModTime(), file)
}

func previewContentType(path string) string {
	ext := strings.ToLower(filepath.Ext(path))
	if contentType, ok := previewContentTypes[ext]; ok {
		return contentType
	}
	return mime.TypeByExtension(ext)
}

// browserProbeResponse tells the client whether an iframe may load target.
// reason is empty when it may; otherwise it names the refusal the browser
// would hit so the panel can explain it instead of showing a blank frame.
type browserProbeResponse struct {
	URL        string `json:"url"`
	Embeddable bool   `json:"embeddable"`
	Reason     string `json:"reason,omitempty"`
}

// probeBrowser fetches the target headers because a page cannot read a
// cross-origin framing policy, and a blocked iframe exposes no error event.
func (s *Server) probeBrowser(w http.ResponseWriter, r *http.Request) {
	target, err := url.Parse(r.URL.Query().Get("url"))
	if err != nil || target.Host == "" || (target.Scheme != "http" && target.Scheme != "https") {
		protocol.WriteError(w, protocol.Errorf(protocol.CodeBadRequest, "url must be an http or https address"))
		return
	}
	parent, err := browserParentOrigin(r.URL.Query().Get("origin"), r)
	if err != nil {
		protocol.WriteError(w, protocol.Errorf(protocol.CodeBadRequest, "%v", err))
		return
	}
	if mixedContentBlocked(parent, target) {
		writeJSON(w, http.StatusOK, browserProbeResponse{URL: target.String(), Reason: "mixed_content"})
		return
	}

	request, err := http.NewRequestWithContext(r.Context(), http.MethodGet, target.String(), nil)
	if err != nil {
		protocol.WriteError(w, protocol.Errorf(protocol.CodeBadRequest, "invalid url: %v", err))
		return
	}
	request.Header.Set("User-Agent", "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36")
	request.Header.Set("Accept", "text/html,application/xhtml+xml,application/xml;q=0.9,*/*;q=0.8")

	client := &http.Client{Timeout: browserProbeTimeout}
	response, err := client.Do(request)
	if err != nil {
		writeJSON(w, http.StatusOK, browserProbeResponse{URL: target.String(), Reason: "unreachable"})
		return
	}
	_ = response.Body.Close()

	final := response.Request.URL
	reason := frameBlockReason(response.Header, final, parent)
	writeJSON(w, http.StatusOK, browserProbeResponse{
		URL:        final.String(),
		Embeddable: reason == "",
		Reason:     reason,
	})
}
