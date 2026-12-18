package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"unicode/utf8"

	"github.com/aaronburt/j3/internal/ipc"
)

const (
	defaultSearchResults = 100
	maxSearchResults     = 1000
	maxMatchTextBytes    = 500
	binarySniffBytes     = 8000
	maxReadFileBytes     = 8 << 20
	maxReadBytesLimit    = 10 << 20
)

func fail(w http.ResponseWriter, status int, err error) {
	writeJSON(w, status, ipc.ErrorResponse{Error: err.Error()})
}

func cleanPath(p string) (string, error) {
	if p == "" {
		return "", fmt.Errorf("path is required")
	}
	if !filepath.IsAbs(p) {
		p = filepath.Join(defaultCwd, p)
	}
	return filepath.Clean(p), nil
}

func checkNoSymlinksUnder(root, target string) error {
	cleanRoot := filepath.Clean(root)
	cleanTarget := filepath.Clean(target)
	if cleanTarget != cleanRoot && !strings.HasPrefix(cleanTarget, cleanRoot+string(filepath.Separator)) {
		return nil
	}
	rel, err := filepath.Rel(cleanRoot, cleanTarget)
	if err != nil || rel == "." {
		return nil
	}
	cur := cleanRoot
	for _, part := range strings.Split(rel, string(filepath.Separator)) {
		cur = filepath.Join(cur, part)
		info, err := os.Lstat(cur)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				return nil
			}
			return err
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("refusing to follow symlink %q", cur)
		}
	}
	return nil
}

func readRegularBounded(path string, maxBytes int64) ([]byte, os.FileInfo, error) {
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, nil, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, nil, fmt.Errorf("not a regular file")
	}
	if info.Size() > maxBytes {
		return nil, nil, fmt.Errorf("file exceeds %d byte limit", maxBytes)
	}
	data, err := io.ReadAll(io.LimitReader(f, maxBytes+1))
	if err != nil {
		return nil, nil, err
	}
	if int64(len(data)) > maxBytes {
		return nil, nil, fmt.Errorf("file exceeds %d byte limit", maxBytes)
	}
	return data, info, nil
}

func writeFileAtomicNoFollow(path string, data []byte, perm os.FileMode) error {
	if err := checkNoSymlinksUnder(defaultCwd, path); err != nil {
		return err
	}
	if info, err := os.Lstat(path); err == nil {
		if info.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("refusing to overwrite symlink %q", path)
		}
		if !info.Mode().IsRegular() {
			return fmt.Errorf("not a regular file")
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, ".jammy-tmp-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			os.Remove(tmpName)
		}
	}()
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Chmod(perm); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := checkNoSymlinksUnder(defaultCwd, path); err != nil {
		return err
	}
	if err := os.Rename(tmpName, path); err != nil {
		return err
	}
	cleanup = false
	return nil
}

func truncateUTF8(s string, maxBytes int) string {
	if len(s) <= maxBytes {
		return s
	}
	n := maxBytes
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n]
}

func (d *daemon) fsRead(w http.ResponseWriter, r *http.Request) {
	var req ipc.FileReadRequest
	if !decode(w, r, &req) {
		return
	}
	path, err := cleanPath(req.Path)
	if err != nil {
		fail(w, http.StatusBadRequest, err)
		return
	}
	data, _, err := readRegularBounded(path, maxReadFileBytes)
	if err != nil {
		status := http.StatusInternalServerError
		if errors.Is(err, os.ErrNotExist) {
			status = http.StatusNotFound
		} else if errors.Is(err, syscall.ELOOP) || strings.Contains(err.Error(), "not a regular file") || strings.Contains(err.Error(), "exceeds") {
			status = http.StatusBadRequest
		}
		fail(w, status, err)
		return
	}
	if bytes.IndexByte(data[:min(len(data), binarySniffBytes)], 0) >= 0 {
		writeJSON(w, http.StatusOK, ipc.FileReadResponse{IsBinary: true})
		return
	}
	lines := strings.Split(string(data), "\n")
	if n := len(lines); n > 0 && lines[n-1] == "" {
		lines = lines[:n-1]
	}
	start := max(req.StartLine, 1)
	end := req.EndLine
	if end <= 0 || end > len(lines) {
		end = len(lines)
	}
	content := ""
	if start <= end {
		content = strings.Join(lines[start-1:end], "\n")
	}
	writeJSON(w, http.StatusOK, ipc.FileReadResponse{Content: content, TotalLines: len(lines)})
}

func (d *daemon) fsReadBytes(w http.ResponseWriter, r *http.Request) {
	var req ipc.FileReadBytesRequest
	if !decode(w, r, &req) {
		return
	}
	path, err := cleanPath(req.Path)
	if err != nil {
		fail(w, http.StatusBadRequest, err)
		return
	}
	limit := int64(req.MaxBytes)
	if limit <= 0 || limit > maxReadBytesLimit {
		limit = maxReadBytesLimit
	}
	data, _, err := readRegularBounded(path, limit)
	if err != nil {
		status := http.StatusInternalServerError
		if errors.Is(err, os.ErrNotExist) {
			status = http.StatusNotFound
		} else if errors.Is(err, syscall.ELOOP) || strings.Contains(err.Error(), "not a regular file") || strings.Contains(err.Error(), "exceeds") {
			status = http.StatusBadRequest
		}
		fail(w, status, err)
		return
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	w.WriteHeader(http.StatusOK)
	w.Write(data)
}

func (d *daemon) fsWrite(w http.ResponseWriter, r *http.Request) {
	var req ipc.FileWriteRequest
	if !decode(w, r, &req) {
		return
	}
	path, err := cleanPath(req.Path)
	if err != nil {
		fail(w, http.StatusBadRequest, err)
		return
	}
	if err := checkNoSymlinksUnder(defaultCwd, filepath.Dir(path)); err != nil {
		fail(w, http.StatusBadRequest, err)
		return
	}
	if req.CreateDirs {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			fail(w, http.StatusInternalServerError, err)
			return
		}
	}
	if err := writeFileAtomicNoFollow(path, writeData(req), 0o644); err != nil {
		status := http.StatusInternalServerError
		if strings.Contains(err.Error(), "symlink") || strings.Contains(err.Error(), "not a regular file") {
			status = http.StatusBadRequest
		}
		fail(w, status, err)
		return
	}
	writeJSON(w, http.StatusOK, struct{}{})
}

func writeData(req ipc.FileWriteRequest) []byte {
	if req.ContentBytes != nil {
		return req.ContentBytes
	}
	return []byte(req.Content)
}

func (d *daemon) fsPatch(w http.ResponseWriter, r *http.Request) {
	var req ipc.FilePatchRequest
	if !decode(w, r, &req) {
		return
	}
	path, err := cleanPath(req.Path)
	if err != nil {
		fail(w, http.StatusBadRequest, err)
		return
	}
	if req.OldText == "" {
		fail(w, http.StatusBadRequest, fmt.Errorf("old_text is required"))
		return
	}
	data, info, err := readRegularBounded(path, maxReadFileBytes)
	if err != nil {
		status := http.StatusInternalServerError
		if errors.Is(err, os.ErrNotExist) {
			status = http.StatusNotFound
		} else if errors.Is(err, syscall.ELOOP) || strings.Contains(err.Error(), "not a regular file") || strings.Contains(err.Error(), "exceeds") {
			status = http.StatusBadRequest
		}
		fail(w, status, err)
		return
	}
	text := string(data)
	switch n := strings.Count(text, req.OldText); {
	case n == 0:
		fail(w, http.StatusConflict, fmt.Errorf("old_text not found"))
		return
	case n > 1:
		fail(w, http.StatusConflict, fmt.Errorf("old_text matches %d times", n))
		return
	}
	patched := strings.Replace(text, req.OldText, req.NewText, 1)
	if err := writeFileAtomicNoFollow(path, []byte(patched), info.Mode().Perm()); err != nil {
		status := http.StatusInternalServerError
		if strings.Contains(err.Error(), "symlink") || strings.Contains(err.Error(), "not a regular file") {
			status = http.StatusBadRequest
		}
		fail(w, status, err)
		return
	}
	writeJSON(w, http.StatusOK, struct{}{})
}

type rgEvent struct {
	Type string `json:"type"`
	Data struct {
		Path       struct{ Text string } `json:"path"`
		Lines      struct{ Text string } `json:"lines"`
		LineNumber int                   `json:"line_number"`
	} `json:"data"`
}

func (d *daemon) fsSearch(w http.ResponseWriter, r *http.Request) {
	var req ipc.FileSearchRequest
	if !decode(w, r, &req) {
		return
	}
	if req.Pattern == "" {
		fail(w, http.StatusBadRequest, fmt.Errorf("pattern is required"))
		return
	}
	root := req.Path
	if root == "" {
		root = defaultCwd
	}
	root, err := cleanPath(root)
	if err != nil {
		fail(w, http.StatusBadRequest, err)
		return
	}
	limit := req.MaxResults
	if limit <= 0 {
		limit = defaultSearchResults
	}
	limit = min(limit, maxSearchResults)

	args := []string{"--json"}
	if req.Glob != "" {
		args = append(args, "--glob="+req.Glob)
	}
	args = append(args, "-e", req.Pattern, "--", root)
	cmd := exec.CommandContext(r.Context(), "rg", args...)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		fail(w, http.StatusInternalServerError, err)
		return
	}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		fail(w, http.StatusInternalServerError, err)
		return
	}

	matches := []ipc.FileMatch{}
	sc := bufio.NewScanner(stdout)
	sc.Buffer(make([]byte, 0, 64<<10), 8<<20)
	for len(matches) < limit && sc.Scan() {
		var ev rgEvent
		if json.Unmarshal(sc.Bytes(), &ev) != nil || ev.Type != "match" {
			continue
		}
		text := truncateUTF8(strings.TrimRight(ev.Data.Lines.Text, "\r\n"), maxMatchTextBytes)
		matches = append(matches, ipc.FileMatch{Path: ev.Data.Path.Text, Line: ev.Data.LineNumber, Text: text})
	}
	scanErr := sc.Err()
	killed := false
	if len(matches) >= limit {
		killed = true
		_ = cmd.Process.Kill()
	}
	waitErr := cmd.Wait()
	if !killed {
		if scanErr != nil {
			fail(w, http.StatusInternalServerError, scanErr)
			return
		}
		if waitErr != nil {
			var ee *exec.ExitError
			if !errors.As(waitErr, &ee) || ee.ExitCode() != 1 {
				msg := strings.TrimSpace(stderr.String())
				if msg == "" {
					msg = waitErr.Error()
				}
				status := http.StatusInternalServerError
				if errors.As(waitErr, &ee) && ee.ExitCode() == 2 {
					status = http.StatusBadRequest
				}
				fail(w, status, errors.New(msg))
				return
			}
		}
	}
	writeJSON(w, http.StatusOK, ipc.FileSearchResponse{Matches: matches})
}
