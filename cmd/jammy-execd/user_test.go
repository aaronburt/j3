package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestServeOneRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "a.txt")
	if err := os.WriteFile(path, []byte("one\ntwo\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := serveOne(newDaemon(), "/fs/read", strings.NewReader(`{"path":"`+path+`"}`), &out); err != nil {
		t.Fatal(err)
	}
	status, contentType, body, ok := parseHelperOutput(out.Bytes())
	if !ok || status != 200 || contentType != "application/json" || !strings.Contains(string(body), `one\ntwo`) {
		t.Fatalf("%v %d %q %q", ok, status, contentType, body)
	}
	if _, _, _, ok := parseHelperOutput([]byte("garbage")); ok {
		t.Fatal("accepted garbage")
	}
}

func TestUnknownPackages(t *testing.T) {
	known := []byte("jq\nlibfoo1\n")
	if got := unknownPackages([]string{"jq", "lib.+"}, known); len(got) != 1 || got[0] != "lib.+" {
		t.Fatalf("%v", got)
	}
}
