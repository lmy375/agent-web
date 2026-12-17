package server

import (
	"errors"
	"mime"
	"net"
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

func browserParentOrigin(raw string, r *http.Request) (*url.URL, error) {
	if raw == "" {
		scheme := "http"
		if r.TLS != nil {
			scheme = "https"
		}
		raw = scheme + "://" + r.Host
	}
	parsed, err := url.Parse(raw)
	if err != nil || parsed.Host == "" || (parsed.Scheme != "http" && parsed.Scheme != "https") {
		return nil, errors.New("origin must be an http or https origin")
	}
	return &url.URL{Scheme: strings.ToLower(parsed.Scheme), Host: parsed.Host}, nil
}

func mixedContentBlocked(parent, target *url.URL) bool {
	if !strings.EqualFold(parent.Scheme, "https") || !strings.EqualFold(target.Scheme, "http") {
		return false
	}
	host := target.Hostname()
	if strings.EqualFold(host, "localhost") || strings.HasSuffix(strings.ToLower(host), ".localhost") {
		return false
	}
	address := net.ParseIP(host)
	return address == nil || !address.IsLoopback()
}

func frameBlockReason(header http.Header, target, parent *url.URL) string {
	for _, value := range header.Values("X-Frame-Options") {
		for _, part := range strings.Split(value, ",") {
			switch strings.ToUpper(strings.TrimSpace(part)) {
			case "DENY", "ALLOW-FROM":
				return "x_frame_options"
			case "SAMEORIGIN":
				if !sameOrigin(target, parent) {
					return "x_frame_options"
				}
			}
		}
	}
	for _, policy := range header.Values("Content-Security-Policy") {
		for _, directive := range strings.Split(policy, ";") {
			fields := strings.Fields(directive)
			if len(fields) == 0 || !strings.EqualFold(fields[0], "frame-ancestors") {
				continue
			}
			if !frameAncestorsAllow(fields[1:], target, parent) {
				return "frame_ancestors"
			}
		}
	}
	return ""
}

func frameAncestorsAllow(sources []string, target, parent *url.URL) bool {
	if len(sources) == 0 {
		return false
	}
	for _, source := range sources {
		if sourceAllows(source, target, parent) {
			return true
		}
	}
	return false
}

func sourceAllows(source string, target, parent *url.URL) bool {
	source = strings.TrimSpace(source)
	switch source {
	case "", "'none'":
		return false
	case "*":
		return true
	case "'self'":
		return sameOrigin(target, parent)
	}
	if strings.HasPrefix(source, "'") {
		return false
	}

	if strings.HasSuffix(source, ":") && !strings.Contains(source, "/") {
		return schemeMatches(strings.TrimSuffix(source, ":"), parent.Scheme)
	}

	scheme := ""
	rest := source
	if strings.Contains(source, "://") {
		parsed, err := url.Parse(source)
		if err != nil || parsed.Host == "" {
			return false
		}
		scheme = parsed.Scheme
		rest = parsed.Host
	} else if strings.HasPrefix(source, "//") {
		parsed, err := url.Parse("https:" + source)
		if err != nil || parsed.Host == "" {
			return false
		}
		rest = parsed.Host
	}
	hostPattern, portPattern := splitHostPortPattern(rest)
	if hostPattern == "" {
		return false
	}
	if scheme != "" && !schemeMatches(scheme, parent.Scheme) {
		return false
	}
	if !hostMatches(hostPattern, parent.Hostname()) {
		return false
	}
	portScheme := scheme
	if portScheme == "" {
		portScheme = parent.Scheme
	}
	return portMatches(portPattern, portScheme, parent)
}

func splitHostPortPattern(hostPort string) (string, string) {
	if strings.HasPrefix(hostPort, "[") {
		if end := strings.Index(hostPort, "]"); end >= 0 {
			remainder := hostPort[end+1:]
			if strings.HasPrefix(remainder, ":") {
				return hostPort[:end+1], remainder[1:]
			}
			return hostPort[:end+1], ""
		}
	}
	if index := strings.LastIndex(hostPort, ":"); index >= 0 {
		return hostPort[:index], hostPort[index+1:]
	}
	return hostPort, ""
}

func hostMatches(pattern, host string) bool {
	pattern = strings.ToLower(strings.Trim(pattern, "[]"))
	host = strings.ToLower(strings.Trim(host, "[]"))
	if pattern == "*" {
		return host != ""
	}
	if strings.HasPrefix(pattern, "*.") {
		suffix := strings.TrimPrefix(pattern, "*.")
		return host == suffix || strings.HasSuffix(host, "."+suffix)
	}
	return host == pattern
}

func portMatches(pattern, scheme string, parent *url.URL) bool {
	port := effectivePort(parent)
	if pattern == "" {
		return port == defaultPort(scheme)
	}
	if pattern == "*" {
		return true
	}
	return pattern == port
}

func schemeMatches(source, target string) bool {
	source, target = strings.ToLower(source), strings.ToLower(target)
	return source == target || (source == "http" && target == "https")
}

func sameOrigin(a, b *url.URL) bool {
	if !strings.EqualFold(a.Scheme, b.Scheme) || !strings.EqualFold(a.Hostname(), b.Hostname()) {
		return false
	}
	return effectivePort(a) == effectivePort(b)
}

func effectivePort(u *url.URL) string {
	if port := u.Port(); port != "" {
		return port
	}
	return defaultPort(u.Scheme)
}

func defaultPort(scheme string) string {
	switch strings.ToLower(scheme) {
	case "http", "ws":
		return "80"
	case "https", "wss":
		return "443"
	}
	return ""
}
