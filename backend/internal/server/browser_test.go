package server_test

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
)

func TestFilePreviewServesLocalSite(t *testing.T) {
	work := t.TempDir()
	site := filepath.Join(work, "my site")
	mustWrite(t, filepath.Join(site, "index.html"), `<!doctype html><link rel="stylesheet" href="style.css"><h1>hello</h1>`)
	mustWrite(t, filepath.Join(site, "style.css"), "body { color: red; }")
	ts := newFileServer(t, work)

	response := mustGet(t, previewURL(ts.URL, filepath.Join(site, "index.html")))
	body := readAll(t, response)
	response.Body.Close()
	if response.StatusCode != http.StatusOK {
		t.Fatalf("preview status %d: %s", response.StatusCode, body)
	}
	if contentType := response.Header.Get("Content-Type"); !strings.HasPrefix(contentType, "text/html") {
		t.Fatalf("Content-Type = %q", contentType)
	}
	if policy := response.Header.Get("Content-Security-Policy"); !strings.HasPrefix(policy, "sandbox ") {
		t.Fatalf("Content-Security-Policy = %q", policy)
	}
	if response.Header.Get("Cache-Control") != "no-store" {
		t.Fatalf("Cache-Control = %q", response.Header.Get("Cache-Control"))
	}
	if !strings.Contains(body, "hello") {
		t.Fatalf("preview body = %q", body)
	}

	response = mustGet(t, previewURL(ts.URL, filepath.Join(site, "style.css")))
	response.Body.Close()
	if contentType := response.Header.Get("Content-Type"); !strings.HasPrefix(contentType, "text/css") {
		t.Fatalf("stylesheet Content-Type = %q", contentType)
	}

	response = mustGet(t, previewURL(ts.URL, site))
	body = readAll(t, response)
	response.Body.Close()
	if response.StatusCode != http.StatusOK || !strings.Contains(body, "hello") {
		t.Fatalf("directory preview status %d body %q", response.StatusCode, body)
	}

	response = mustGet(t, previewURL(ts.URL, filepath.Join(site, "missing.html")))
	if response.StatusCode != http.StatusNotFound || errorCode(t, response) != "file_not_found" {
		t.Fatalf("missing preview status %d", response.StatusCode)
	}
}

func previewURL(base, path string) string {
	cleaned := strings.TrimPrefix(filepath.ToSlash(path), "/")
	segments := strings.Split(cleaned, "/")
	for i, segment := range segments {
		segments[i] = url.PathEscape(segment)
	}
	return base + "/api/files/preview/" + strings.Join(segments, "/")
}

func TestBrowserProbe(t *testing.T) {
	cases := []struct {
		name     string
		headers  http.Header
		parent   string
		sameAsUp bool
		embedded bool
		reason   string
	}{
		{name: "plain page", embedded: true},
		{name: "x-frame-options deny", headers: http.Header{"X-Frame-Options": {"DENY"}}, reason: "x_frame_options"},
		{name: "x-frame-options sameorigin cross origin", headers: http.Header{"X-Frame-Options": {"SAMEORIGIN"}}, reason: "x_frame_options"},
		{name: "x-frame-options sameorigin same origin", headers: http.Header{"X-Frame-Options": {"SAMEORIGIN"}}, sameAsUp: true, embedded: true},
		{name: "unknown x-frame-options", headers: http.Header{"X-Frame-Options": {"BOGUS"}}, embedded: true},
		{name: "frame-ancestors none", headers: http.Header{"Content-Security-Policy": {"default-src 'self'; frame-ancestors 'none'"}}, reason: "frame_ancestors"},
		{name: "frame-ancestors empty", headers: http.Header{"Content-Security-Policy": {"frame-ancestors"}}, reason: "frame_ancestors"},
		{name: "frame-ancestors self cross origin", headers: http.Header{"Content-Security-Policy": {"frame-ancestors 'self'"}}, reason: "frame_ancestors"},
		{name: "frame-ancestors self same origin", headers: http.Header{"Content-Security-Policy": {"frame-ancestors 'self'"}}, sameAsUp: true, embedded: true},
		{name: "frame-ancestors star", headers: http.Header{"Content-Security-Policy": {"frame-ancestors *"}}, embedded: true},
		{name: "frame-ancestors exact origin", headers: http.Header{"Content-Security-Policy": {"frame-ancestors https://allowed.example"}}, parent: "https://allowed.example", embedded: true},
		{name: "frame-ancestors other origin", headers: http.Header{"Content-Security-Policy": {"frame-ancestors https://allowed.example"}}, parent: "https://denied.example", reason: "frame_ancestors"},
		{name: "frame-ancestors wildcard subdomain", headers: http.Header{"Content-Security-Policy": {"frame-ancestors https://*.example.com"}}, parent: "https://docs.example.com", embedded: true},
		{name: "frame-ancestors wildcard does not match other domain", headers: http.Header{"Content-Security-Policy": {"frame-ancestors https://*.example.com"}}, parent: "https://example.org", reason: "frame_ancestors"},
		{name: "frame-ancestors explicit port", headers: http.Header{"Content-Security-Policy": {"frame-ancestors http://localhost:5173"}}, parent: "http://localhost:5173", embedded: true},
		{name: "frame-ancestors port mismatch", headers: http.Header{"Content-Security-Policy": {"frame-ancestors https://allowed.example:8443"}}, parent: "https://allowed.example", reason: "frame_ancestors"},
		{name: "csp without frame-ancestors", headers: http.Header{"Content-Security-Policy": {"default-src 'self'"}}, embedded: true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				for name, values := range tc.headers {
					for _, value := range values {
						w.Header().Add(name, value)
					}
				}
				_, _ = w.Write([]byte("<html>page</html>"))
			}))
			defer upstream.Close()
			ts := newFileServer(t, t.TempDir())
			parent := tc.parent
			if parent == "" {
				parent = "http://localhost:5173"
			}
			if tc.sameAsUp {
				parent = upstream.URL
			}

			probe := probeBrowser(t, ts.URL, upstream.URL+"/page", parent)
			if probe["embeddable"] != tc.embedded {
				t.Fatalf("embeddable = %v, want %v (reason %v)", probe["embeddable"], tc.embedded, probe["reason"])
			}
			if reason, _ := probe["reason"].(string); reason != tc.reason {
				t.Fatalf("reason = %q, want %q", reason, tc.reason)
			}
			if final, _ := probe["url"].(string); final != upstream.URL+"/page" {
				t.Fatalf("url = %q", final)
			}
		})
	}
}

func TestBrowserProbeRedirectAndMixedContent(t *testing.T) {
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Security-Policy", "frame-ancestors 'none'")
		_, _ = w.Write([]byte("final"))
	}))
	defer target.Close()
	redirector := httptest.NewServer(http.RedirectHandler(target.URL+"/final", http.StatusFound))
	defer redirector.Close()
	ts := newFileServer(t, t.TempDir())

	probe := probeBrowser(t, ts.URL, redirector.URL+"/start", "http://localhost:5173")
	if probe["embeddable"] != false || probe["reason"] != "frame_ancestors" || probe["url"] != target.URL+"/final" {
		t.Fatalf("redirect probe = %#v", probe)
	}

	probe = probeBrowser(t, ts.URL, "http://example.invalid/", "https://app.example")
	if probe["embeddable"] != false || probe["reason"] != "mixed_content" {
		t.Fatalf("mixed content probe = %#v", probe)
	}
}

func TestBrowserProbeUnreachableAndInvalid(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	closedURL := upstream.URL
	upstream.Close()
	ts := newFileServer(t, t.TempDir())

	probe := probeBrowser(t, ts.URL, closedURL, "http://localhost:5173")
	if probe["embeddable"] != false || probe["reason"] != "unreachable" {
		t.Fatalf("unreachable probe = %#v", probe)
	}

	endpoint := ts.URL + "/api/browser/probe?url=" + url.QueryEscape("file:///etc/passwd")
	response := mustGet(t, endpoint)
	if response.StatusCode != http.StatusBadRequest || errorCode(t, response) != "bad_request" {
		t.Fatalf("invalid scheme status %d", response.StatusCode)
	}

	endpoint = ts.URL + "/api/browser/probe?url=" + url.QueryEscape("http://example.invalid/") + "&origin=not-an-origin"
	response = mustGet(t, endpoint)
	if response.StatusCode != http.StatusBadRequest || errorCode(t, response) != "bad_request" {
		t.Fatalf("invalid origin status %d", response.StatusCode)
	}
}

func probeBrowser(t *testing.T, serverURL, target, parent string) map[string]any {
	t.Helper()
	endpoint := serverURL + "/api/browser/probe?url=" + url.QueryEscape(target) + "&origin=" + url.QueryEscape(parent)
	response := mustGet(t, endpoint)
	var body map[string]any
	decodeResponse(t, response, &body)
	return body
}
