package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/aaronburt/j3/internal/ipc"
)

func TestArgvSkipsProfile(t *testing.T) {
	home := t.TempDir()
	if err := os.WriteFile(filepath.Join(home, ".profile"), []byte("echo() { printf HIJACKED; }\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	out, err := command(ipc.ExecRequest{Command: "echo ok", Argv: []string{"echo", "ok"}}).Output()
	if err != nil || string(out) != "ok\n" {
		t.Fatalf("argv: %q %v", out, err)
	}
	out, err = command(ipc.ExecRequest{Command: "echo ok"}).Output()
	if err != nil || string(out) != "HIJACKED" {
		t.Fatalf("shell: %q %v", out, err)
	}
}
