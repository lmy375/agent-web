package fsx

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
	"unicode/utf8"
)

// MaxTextFileBytes is the largest file the editor opens or saves. Larger files
// stay downloadable from the browser but are not streamed into a textarea.
const MaxTextFileBytes = 2 << 20

var (
	ErrNotText  = errors.New("file is not UTF-8 text")
	ErrTooLarge = errors.New("file is too large to edit")
	ErrNotFile  = errors.New("path is not a regular file")
)

type FileEntry struct {
	Name       string    `json:"name"`
	Path       string    `json:"path"`
	IsDir      bool      `json:"is_dir"`
	Size       int64     `json:"size"`
	ModifiedAt time.Time `json:"modified_at"`
}

type DirListing struct {
	Path    string      `json:"path"`
	Entries []FileEntry `json:"entries"`
}

type TextFile struct {
	Path       string    `json:"path"`
	Content    string    `json:"content"`
	Size       int64     `json:"size"`
	ModifiedAt time.Time `json:"modified_at"`
}

// ResolvePath makes a request path absolute and clean without following
// symlinks, so deleting a link removes the link itself.
func ResolvePath(path string) (string, error) {
	if path == "" {
		return "", errors.New("path is required")
	}
	if strings.ContainsRune(path, '\x00') {
		return "", errors.New("path contains a NUL byte")
	}
	abs, err := filepath.Abs(expandHome(path))
	if err != nil {
		return "", err
	}
	return filepath.Clean(abs), nil
}

// List returns the visible entries of one directory, directories first. A
// symlink is described by its target; a broken link still appears as a file.
func List(path string) (DirListing, error) {
	entries, err := os.ReadDir(path)
	if err != nil {
		return DirListing{}, err
	}
	out := make([]FileEntry, 0, len(entries))
	for _, e := range entries {
		full := filepath.Join(path, e.Name())
		info, err := os.Stat(full)
		if err != nil {
			info, err = e.Info()
			if err != nil {
				continue
			}
		}
		out = append(out, FileEntry{
			Name: e.Name(), Path: full, IsDir: info.IsDir(),
			Size: info.Size(), ModifiedAt: info.ModTime().UTC(),
		})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].IsDir != out[j].IsDir {
			return out[i].IsDir
		}
		left, right := strings.ToLower(out[i].Name), strings.ToLower(out[j].Name)
		if left != right {
			return left < right
		}
		return out[i].Name < out[j].Name
	})
	return DirListing{Path: path, Entries: out}, nil
}

func ReadText(path string) (TextFile, error) {
	info, err := os.Stat(path)
	if err != nil {
		return TextFile{}, err
	}
	if !info.Mode().IsRegular() {
		return TextFile{}, fmt.Errorf("%s: %w", path, ErrNotFile)
	}
	if info.Size() > MaxTextFileBytes {
		return TextFile{}, fmt.Errorf("%s (%d bytes): %w", path, info.Size(), ErrTooLarge)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return TextFile{}, err
	}
	if bytes.IndexByte(data, 0) >= 0 || !utf8.Valid(data) {
		return TextFile{}, fmt.Errorf("%s: %w", path, ErrNotText)
	}
	return TextFile{Path: path, Content: string(data), Size: info.Size(), ModifiedAt: info.ModTime().UTC()}, nil
}

func WriteText(path, content string) (TextFile, error) {
	if len(content) > MaxTextFileBytes {
		return TextFile{}, fmt.Errorf("%s: %w", path, ErrTooLarge)
	}
	info, err := os.Stat(path)
	if err != nil {
		return TextFile{}, err
	}
	if !info.Mode().IsRegular() {
		return TextFile{}, fmt.Errorf("%s: %w", path, ErrNotFile)
	}
	if err := os.WriteFile(path, []byte(content), info.Mode().Perm()); err != nil {
		return TextFile{}, err
	}
	updated, err := os.Stat(path)
	if err != nil {
		return TextFile{}, err
	}
	return TextFile{Path: path, Content: content, Size: updated.Size(), ModifiedAt: updated.ModTime().UTC()}, nil
}

func Mkdir(path string) error {
	return os.Mkdir(path, 0o755)
}

func Remove(path string) error {
	if _, err := os.Lstat(path); err != nil {
		return err
	}
	return os.RemoveAll(path)
}

// WriteUpload stores one uploaded file inside dir. The uploaded name is
// reduced to its base so a crafted filename cannot escape the directory.
func WriteUpload(dir, name string, src io.Reader) (FileEntry, error) {
	name = filepath.Base(name)
	if name == "." || name == ".." || name == string(filepath.Separator) {
		return FileEntry{}, errors.New("invalid file name")
	}
	info, err := os.Stat(dir)
	if err != nil {
		return FileEntry{}, err
	}
	if !info.IsDir() {
		return FileEntry{}, fmt.Errorf("%s: %w", dir, ErrNotFile)
	}
	target := filepath.Join(dir, name)
	file, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
	if err != nil {
		return FileEntry{}, err
	}
	if _, err := io.Copy(file, src); err != nil {
		_ = file.Close()
		_ = os.Remove(target)
		return FileEntry{}, err
	}
	if err := file.Close(); err != nil {
		_ = os.Remove(target)
		return FileEntry{}, err
	}
	saved, err := os.Stat(target)
	if err != nil {
		return FileEntry{}, err
	}
	return FileEntry{Name: name, Path: target, Size: saved.Size(), ModifiedAt: saved.ModTime().UTC()}, nil
}
