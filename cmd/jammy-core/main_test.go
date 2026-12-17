package main

import (
	"bytes"
	"crypto/sha256"
	"testing"
)

func TestSessionKey(t *testing.T) {
	master := []byte("0123456789abcdef0123456789abcdef")
	base := sessionKey(master, "token-a")
	if len(base) != sha256.Size {
		t.Fatalf("session key length = %d, want %d", len(base), sha256.Size)
	}
	if rotated := sessionKey(master, "token-b"); bytes.Equal(base, rotated) {
		t.Fatal("session key did not change with access token")
	}
	if other := sessionKey([]byte("fedcba9876543210fedcba9876543210"), "token-a"); bytes.Equal(base, other) {
		t.Fatal("session key did not change with master key")
	}
	if raw := sha256.Sum256(master); bytes.Equal(base, raw[:]) {
		t.Fatal("session key must differ from raw master key digest")
	}
	if bytes.Equal(sessionKey([]byte("ab"), "c"), sessionKey([]byte("a"), "bc")) {
		t.Fatal("session key derivation is not length-safe")
	}
}
