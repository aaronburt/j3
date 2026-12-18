package main

import (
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
