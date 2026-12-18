package server

import (
	"errors"
	"io/fs"
	"mime"
	"net/http"
	"os"
	"path/filepath"

	"github.com/lmy375/agent-web/agent-one/fsx"
	"github.com/lmy375/agent-web/agent-one/protocol"
)

const maxUploadBytes = 100 << 20

func (s *Server) requestPath(raw string) (string, error) {
	if raw == "" {
		raw = s.cfg.RootDir
	}
	path, err := fsx.ResolvePath(raw)
	if err != nil {
		return "", protocol.Errorf(protocol.CodeBadRequest, "invalid path: %v", err)
	}
	return path, nil
}

func fileError(err error, path string) error {
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return protocol.Errorf(protocol.CodeFileNotFound, "%s does not exist", path)
	case errors.Is(err, fsx.ErrNotText):
		return protocol.Errorf(protocol.CodeFileNotText, "%s is not UTF-8 text", path)
	case errors.Is(err, fsx.ErrTooLarge):
		return protocol.Errorf(protocol.CodeFileTooLarge, "%s is too large to edit", path)
	case errors.Is(err, fsx.ErrNotFile):
		return protocol.Errorf(protocol.CodeFileInvalid, "%s is not a file", path)
	default:
		return protocol.Errorf(protocol.CodeFileInvalid, "%v", err)
	}
}

func (s *Server) listFiles(w http.ResponseWriter, r *http.Request) {
	path, err := s.requestPath(r.URL.Query().Get("path"))
	if err != nil {
		protocol.WriteError(w, err)
		return
	}
	listing, err := fsx.List(path)
	if err != nil {
		protocol.WriteError(w, fileError(err, path))
		return
	}
	writeJSON(w, http.StatusOK, listing)
}

func (s *Server) readFile(w http.ResponseWriter, r *http.Request) {
	path, err := s.requestPath(r.URL.Query().Get("path"))
	if err != nil {
		protocol.WriteError(w, err)
		return
	}
	file, err := fsx.ReadText(path)
	if err != nil {
		protocol.WriteError(w, fileError(err, path))
		return
	}
	writeJSON(w, http.StatusOK, file)
}

func (s *Server) writeFile(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Path    string `json:"path"`
		Content string `json:"content"`
	}
	if err := readJSON(r, &body); err != nil {
		protocol.WriteError(w, err)
		return
	}
	path, err := s.requestPath(body.Path)
	if err != nil {
		protocol.WriteError(w, err)
		return
	}
	file, err := fsx.WriteText(path, body.Content)
	if err != nil {
		protocol.WriteError(w, fileError(err, path))
		return
	}
	writeJSON(w, http.StatusOK, file)
}

func (s *Server) createFolder(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Path string `json:"path"`
	}
	if err := readJSON(r, &body); err != nil {
		protocol.WriteError(w, err)
		return
	}
	path, err := s.requestPath(body.Path)
	if err != nil {
		protocol.WriteError(w, err)
		return
	}
	if err := fsx.Mkdir(path); err != nil {
		protocol.WriteError(w, fileError(err, path))
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) deleteFile(w http.ResponseWriter, r *http.Request) {
	path, err := s.requestPath(r.URL.Query().Get("path"))
	if err != nil {
		protocol.WriteError(w, err)
		return
	}
	for _, protected := range []string{string(filepath.Separator), filepath.Clean(s.cfg.RootDir), filepath.Clean(s.cfg.DataDir)} {
		if path == protected {
			protocol.WriteError(w, protocol.Errorf(protocol.CodeFileInvalid, "refusing to delete %s", path))
			return
		}
	}
	if err := fsx.Remove(path); err != nil {
		protocol.WriteError(w, fileError(err, path))
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) uploadFile(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, maxUploadBytes+1<<20)
	if err := r.ParseMultipartForm(8 << 20); err != nil {
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			protocol.WriteError(w, protocol.Errorf(protocol.CodeFileTooLarge, "upload is larger than %d bytes", maxUploadBytes))
			return
		}
		protocol.WriteError(w, protocol.Errorf(protocol.CodeBadRequest, "malformed upload: %v", err))
		return
	}
	defer r.MultipartForm.RemoveAll()
	dir, err := s.requestPath(r.FormValue("dir"))
	if err != nil {
		protocol.WriteError(w, err)
		return
	}
	file, header, err := r.FormFile("file")
	if err != nil {
		protocol.WriteError(w, protocol.Errorf(protocol.CodeBadRequest, "missing file part: %v", err))
		return
	}
	defer file.Close()
	entry, err := fsx.WriteUpload(dir, header.Filename, file)
	if err != nil {
		protocol.WriteError(w, fileError(err, filepath.Join(dir, header.Filename)))
		return
	}
	writeJSON(w, http.StatusCreated, entry)
}

// openLocalFile validates path is a regular file, opens it and reports
// failures on w. The caller closes the returned file.
func openLocalFile(w http.ResponseWriter, path string) (*os.File, os.FileInfo, bool) {
	info, err := os.Stat(path)
	if err != nil {
		protocol.WriteError(w, fileError(err, path))
		return nil, nil, false
	}
	if !info.Mode().IsRegular() {
		protocol.WriteError(w, protocol.Errorf(protocol.CodeFileInvalid, "%s is not a file", path))
		return nil, nil, false
	}
	file, err := os.Open(path)
	if err != nil {
		protocol.WriteError(w, fileError(err, path))
		return nil, nil, false
	}
	return file, info, true
}

func (s *Server) downloadFile(w http.ResponseWriter, r *http.Request) {
	path, err := s.requestPath(r.URL.Query().Get("path"))
	if err != nil {
		protocol.WriteError(w, err)
		return
	}
	file, info, ok := openLocalFile(w, path)
	if !ok {
		return
	}
	defer file.Close()
	disposition := mime.FormatMediaType("attachment", map[string]string{"filename": filepath.Base(path)})
	w.Header().Set("Content-Disposition", disposition)
	w.Header().Set("Content-Type", "application/octet-stream")
	http.ServeContent(w, r, filepath.Base(path), info.ModTime(), file)
}
