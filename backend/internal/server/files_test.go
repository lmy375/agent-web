package server_test

import (
	"bytes"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/lmy375/agent-web/backend/internal/chat"
	"github.com/lmy375/agent-web/backend/internal/config"
	"github.com/lmy375/agent-web/backend/internal/fsx"
	"github.com/lmy375/agent-web/backend/internal/server"
)

// newFileServer builds the HTTP shell without any agent backend: the file and
// terminal routes do not need one.
func newFileServer(t *testing.T, work string) *httptest.Server {
	t.Helper()
	cfg := config.Config{
		RootDir: work,
		DataDir: t.TempDir(),
	}
	registry, err := chat.NewRegistry(filepath.Join(cfg.DataDir, "threads.db"))
	if err != nil {
		t.Fatalf("open registry: %v", err)
	}
	t.Cleanup(func() { _ = registry.Close() })
	svc := chat.NewService(registry, chat.NewHub())
	t.Cleanup(svc.Close)
	ts := httptest.NewServer(server.New(cfg, svc))
	t.Cleanup(ts.Close)
	return ts
}

func doJSON(t *testing.T, method, url string, body any) *http.Response {
	t.Helper()
	var reader io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			t.Fatalf("encode %s: %v", url, err)
		}
		reader = bytes.NewReader(raw)
	}
	request, err := http.NewRequest(method, url, reader)
	if err != nil {
		t.Fatalf("build %s %s: %v", method, url, err)
	}
	if body != nil {
		request.Header.Set("Content-Type", "application/json")
	}
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatalf("%s %s: %v", method, url, err)
	}
	return response
}

func decodeResponse(t *testing.T, response *http.Response, into any) {
	t.Helper()
	defer response.Body.Close()
	raw, err := io.ReadAll(response.Body)
	if err != nil {
		t.Fatalf("read response: %v", err)
	}
	if response.StatusCode >= 300 {
		t.Fatalf("status %d: %s", response.StatusCode, raw)
	}
	if into != nil {
		if err := json.Unmarshal(raw, into); err != nil {
			t.Fatalf("decode %s: %v", raw, err)
		}
	}
}

func errorCode(t *testing.T, response *http.Response) string {
	t.Helper()
	defer response.Body.Close()
	var body struct {
		Detail struct {
			Code string `json:"code"`
		} `json:"detail"`
	}
	if err := json.NewDecoder(response.Body).Decode(&body); err != nil {
		t.Fatalf("decode error body: %v", err)
	}
	return body.Detail.Code
}

func TestFileTreeReadAndWrite(t *testing.T) {
	work := t.TempDir()
	mustWrite(t, filepath.Join(work, "notes.txt"), "hello")
	mustWrite(t, filepath.Join(work, "docs", "guide.md"), "# guide")
	mustWrite(t, filepath.Join(work, "image.bin"), "\x00\x01\x02")
	ts := newFileServer(t, work)
	base := ts.URL + "/api/files"

	var listing fsx.DirListing
	decodeResponse(t, mustGet(t, base+"/tree?path="+work), &listing)
	wantOrder := []string{"docs", "image.bin", "notes.txt"}
	if len(listing.Entries) != len(wantOrder) {
		t.Fatalf("entries = %+v", listing.Entries)
	}
	for i, name := range wantOrder {
		if listing.Entries[i].Name != name {
			t.Fatalf("entry %d = %s, want %s (all: %+v)", i, listing.Entries[i].Name, name, listing.Entries)
		}
	}
	if !listing.Entries[0].IsDir || listing.Entries[1].IsDir {
		t.Fatalf("is_dir wrong: %+v", listing.Entries)
	}

	var text fsx.TextFile
	decodeResponse(t, mustGet(t, base+"/content?path="+filepath.Join(work, "notes.txt")), &text)
	if text.Content != "hello" {
		t.Fatalf("content = %q", text.Content)
	}

	response := doJSON(t, "PUT", base+"/content", map[string]string{
		"path": filepath.Join(work, "notes.txt"), "content": "changed\nline two",
	})
	decodeResponse(t, response, &text)
	if text.Content != "changed\nline two" {
		t.Fatalf("saved content = %q", text.Content)
	}
	if onDisk := string(mustRead(t, filepath.Join(work, "notes.txt"))); onDisk != "changed\nline two" {
		t.Fatalf("on disk = %q", onDisk)
	}

	response = mustGet(t, base+"/content?path="+filepath.Join(work, "image.bin"))
	if response.StatusCode != http.StatusUnprocessableEntity || errorCode(t, response) != "file_not_text" {
		t.Fatalf("binary read status %d", response.StatusCode)
	}
	response = mustGet(t, base+"/content?path="+filepath.Join(work, "missing.txt"))
	if response.StatusCode != http.StatusNotFound || errorCode(t, response) != "file_not_found" {
		t.Fatalf("missing read status %d", response.StatusCode)
	}
}

func TestFileFolderUploadDownloadDelete(t *testing.T) {
	work := t.TempDir()
	ts := newFileServer(t, work)
	base := ts.URL + "/api/files"

	response := doJSON(t, "POST", base+"/folder", map[string]string{"path": filepath.Join(work, "new")})
	if response.StatusCode != http.StatusNoContent {
		t.Fatalf("mkdir status %d: %s", response.StatusCode, readAll(t, response))
	}
	response.Body.Close()
	response = doJSON(t, "POST", base+"/folder", map[string]string{"path": filepath.Join(work, "new", "nested")})
	if response.StatusCode != http.StatusNoContent {
		t.Fatalf("nested mkdir status %d: %s", response.StatusCode, readAll(t, response))
	}
	response.Body.Close()
	response = doJSON(t, "POST", base+"/folder", map[string]string{"path": filepath.Join(work, "new")})
	if response.StatusCode != http.StatusBadRequest || errorCode(t, response) != "file_invalid" {
		t.Fatalf("existing folder status %d", response.StatusCode)
	}
	if info, err := os.Stat(filepath.Join(work, "new")); err != nil || !info.IsDir() {
		t.Fatalf("folder not created: %v", err)
	}

	uploaded := uploadFile(t, base+"/upload", filepath.Join(work, "new"), "../../escape.txt", "uploaded body")
	if uploaded.Name != "escape.txt" || uploaded.Path != filepath.Join(work, "new", "escape.txt") {
		t.Fatalf("uploaded entry = %+v", uploaded)
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(work), "escape.txt")); err == nil {
		t.Fatal("upload escaped the target directory")
	}

	download := mustGet(t, base+"/download?path="+filepath.Join(work, "new", "escape.txt"))
	body := readAll(t, download)
	download.Body.Close()
	if body != "uploaded body" {
		t.Fatalf("download body = %q", body)
	}
	if disposition := download.Header.Get("Content-Disposition"); !strings.Contains(disposition, "escape.txt") {
		t.Fatalf("Content-Disposition = %q", disposition)
	}

	response = doJSON(t, "DELETE", base+"?path="+filepath.Join(work, "new"), nil)
	if response.StatusCode != http.StatusNoContent {
		t.Fatalf("delete status %d: %s", response.StatusCode, readAll(t, response))
	}
	response.Body.Close()
	if _, err := os.Stat(filepath.Join(work, "new")); !os.IsNotExist(err) {
		t.Fatalf("folder still exists: %v", err)
	}

	response = doJSON(t, "DELETE", base+"?path="+work, nil)
	if response.StatusCode != http.StatusBadRequest || errorCode(t, response) != "file_invalid" {
		t.Fatalf("deleting the workspace root status %d", response.StatusCode)
	}
	if info, err := os.Stat(work); err != nil || !info.IsDir() {
		t.Fatalf("workspace root was touched: %v", err)
	}
}

func uploadFile(t *testing.T, endpoint, dir, name, content string) fsx.FileEntry {
	t.Helper()
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	if err := writer.WriteField("dir", dir); err != nil {
		t.Fatalf("write dir field: %v", err)
	}
	part, err := writer.CreateFormFile("file", name)
	if err != nil {
		t.Fatalf("create file part: %v", err)
	}
	if _, err := part.Write([]byte(content)); err != nil {
		t.Fatalf("write file part: %v", err)
	}
	if err := writer.Close(); err != nil {
		t.Fatalf("close multipart writer: %v", err)
	}
	request, err := http.NewRequest("POST", endpoint, &body)
	if err != nil {
		t.Fatalf("build upload: %v", err)
	}
	request.Header.Set("Content-Type", writer.FormDataContentType())
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatalf("upload: %v", err)
	}
	var entry fsx.FileEntry
	decodeResponse(t, response, &entry)
	return entry
}

func mustGet(t *testing.T, url string) *http.Response {
	t.Helper()
	response, err := http.Get(url)
	if err != nil {
		t.Fatalf("GET %s: %v", url, err)
	}
	return response
}

func mustWrite(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", path, err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}

func mustRead(t *testing.T, path string) []byte {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	return data
}

func readAll(t *testing.T, response *http.Response) string {
	t.Helper()
	data, err := io.ReadAll(response.Body)
	if err != nil {
		t.Fatalf("read response: %v", err)
	}
	return string(data)
}
