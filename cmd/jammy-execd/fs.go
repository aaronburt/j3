package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/aaronburt/j3/internal/ipc"
)

const (
	defaultSearchResults = 100
	maxSearchResults     = 1000
	maxMatchTextBytes    = 500
	binarySniffBytes     = 8000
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
	data, err := os.ReadFile(path)
	if err != nil {
		fail(w, http.StatusNotFound, err)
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
	if req.CreateDirs {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			fail(w, http.StatusInternalServerError, err)
			return
		}
	}
	if err := os.WriteFile(path, writeData(req), 0o644); err != nil {
		fail(w, http.StatusInternalServerError, err)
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
	data, err := os.ReadFile(path)
	if err != nil {
		fail(w, http.StatusNotFound, err)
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
	info, err := os.Stat(path)
	if err != nil {
		fail(w, http.StatusInternalServerError, err)
		return
	}
	patched := strings.Replace(text, req.OldText, req.NewText, 1)
	if err := os.WriteFile(path, []byte(patched), info.Mode().Perm()); err != nil {
		fail(w, http.StatusInternalServerError, err)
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
		args = append(args, "--glob", req.Glob)
	}
	args = append(args, "-e", req.Pattern, "--", root)
	cmd := exec.CommandContext(r.Context(), "rg", args...)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		fail(w, http.StatusInternalServerError, err)
		return
	}
	if err := cmd.Start(); err != nil {
		fail(w, http.StatusInternalServerError, err)
		return
	}

	matches := []ipc.FileMatch{}
	sc := bufio.NewScanner(stdout)
	sc.Buffer(make([]byte, 0, 64<<10), 8<<20)
	for sc.Scan() && len(matches) < limit {
		var ev rgEvent
		if json.Unmarshal(sc.Bytes(), &ev) != nil || ev.Type != "match" {
			continue
		}
		text := strings.TrimRight(ev.Data.Lines.Text, "\r\n")
		if len(text) > maxMatchTextBytes {
			text = text[:maxMatchTextBytes]
		}
		matches = append(matches, ipc.FileMatch{Path: ev.Data.Path.Text, Line: ev.Data.LineNumber, Text: text})
	}
	if len(matches) >= limit {
		cmd.Process.Kill()
	}
	cmd.Wait()
	writeJSON(w, http.StatusOK, ipc.FileSearchResponse{Matches: matches})
}
