package main

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestCheckNoSymlinksUnder(t *testing.T) {
	root := t.TempDir()
	realDir := filepath.Join(root, "uploads")
	if err := os.MkdirAll(realDir, 0o755); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(realDir, "ok.txt")
	if err := checkNoSymlinksUnder(root, target); err != nil {
		t.Fatalf("clean path rejected: %v", err)
	}
	other := t.TempDir()
	linkDir := filepath.Join(root, "linkdir")
	if err := os.Symlink(other, linkDir); err != nil {
		t.Fatal(err)
	}
	if err := checkNoSymlinksUnder(root, filepath.Join(linkDir, "x.txt")); err == nil {
		t.Fatal("symlink parent dir was allowed")
	}
}

func TestReadRegularBounded(t *testing.T) {
	dir := t.TempDir()
	okFile := filepath.Join(dir, "ok.txt")
	if err := os.WriteFile(okFile, []byte("hello"), 0o644); err != nil {
		t.Fatal(err)
	}
	data, _, err := readRegularBounded(okFile, 10)
	if err != nil || string(data) != "hello" {
		t.Fatalf("got %q %v", data, err)
	}
	if _, _, err := readRegularBounded(okFile, 3); err == nil {
		t.Fatal("oversized file was allowed")
	}
	sym := filepath.Join(dir, "sym.txt")
	if err := os.Symlink(okFile, sym); err != nil {
		t.Fatal(err)
	}
	if _, _, err := readRegularBounded(sym, 10); err == nil {
		t.Fatal("symlink file was allowed")
	}
}

func TestWriteFileAtomicNoFollow(t *testing.T) {
	dir := t.TempDir()
	dest := filepath.Join(dir, "note.txt")
	if err := writeFileAtomicNoFollow(dest, []byte("v1"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := writeFileAtomicNoFollow(dest, []byte("v2"), 0o644); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(dest)
	if err != nil || string(got) != "v2" {
		t.Fatalf("got %q %v", got, err)
	}
	victim := filepath.Join(dir, "victim.txt")
	if err := os.WriteFile(victim, []byte("keep"), 0o644); err != nil {
		t.Fatal(err)
	}
	sym := filepath.Join(dir, "sym.txt")
	if err := os.Symlink(victim, sym); err != nil {
		t.Fatal(err)
	}
	if err := writeFileAtomicNoFollow(sym, []byte("pwn"), 0o644); err == nil {
		t.Fatal("overwrite through symlink was allowed")
	}
	after, err := os.ReadFile(victim)
	if err != nil || string(after) != "keep" {
		t.Fatalf("victim modified: %q %v", after, err)
	}
}

func TestTruncateUTF8(t *testing.T) {
	s := strings.Repeat("a", 5) + "é" + strings.Repeat("b", 5)
	got := truncateUTF8(s, 6)
	if !utf8.ValidString(got) || got != "aaaaa" {
		t.Fatalf("got %q valid=%v", got, utf8.ValidString(got))
	}
}

func TestFSReadBytes(t *testing.T) {
	dir := t.TempDir()
	png := []byte{0x89, 'P', 'N', 'G', 0, 1, 2, 0xff}
	path := filepath.Join(dir, "img.png")
	if err := os.WriteFile(path, png, 0o644); err != nil {
		t.Fatal(err)
	}
	sym := filepath.Join(dir, "sym.png")
	if err := os.Symlink(path, sym); err != nil {
		t.Fatal(err)
	}
	d := newDaemon()
	h := d.routes()

	call := func(p string, max int) *httptest.ResponseRecorder {
		body, _ := json.Marshal(map[string]any{"path": p, "max_bytes": max})
		req := httptest.NewRequest(http.MethodPost, "/fs/read-bytes", bytes.NewReader(body))
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}

	rec := call(path, 1024)
	if rec.Code != http.StatusOK || rec.Header().Get("Content-Type") != "application/octet-stream" {
		t.Fatalf("status=%d ct=%q body=%q", rec.Code, rec.Header().Get("Content-Type"), rec.Body.String())
	}
	got, _ := io.ReadAll(rec.Result().Body)
	if !bytes.Equal(got, png) {
		t.Fatalf("got %x want %x", got, png)
	}

	if rec := call(path, 4); rec.Code != http.StatusBadRequest {
		t.Fatalf("oversized status=%d want 400", rec.Code)
	}
	if rec := call(sym, 1024); rec.Code != http.StatusBadRequest {
		t.Fatalf("symlink status=%d want 400", rec.Code)
	}
	if rec := call(filepath.Join(dir, "missing.png"), 1024); rec.Code != http.StatusNotFound {
		t.Fatalf("missing status=%d want 404", rec.Code)
	}
}
