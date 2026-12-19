package main

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func writeLog(t *testing.T, dir, name string, size int, mod time.Time) string {
	t.Helper()
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	// Sparse: the reported size is what pruning counts, without using disk.
	if err := os.Truncate(p, int64(size)); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(p, mod, mod); err != nil {
		t.Fatal(err)
	}
	return p
}

func exists(p string) bool {
	_, err := os.Lstat(p)
	return err == nil
}

func TestPruneExecLogsByAge(t *testing.T) {
	dir := t.TempDir()
	now := time.Now()
	fresh := writeLog(t, dir, "fresh.log", 10, now.Add(-time.Hour))
	stale := writeLog(t, dir, "stale.log", 10, now.Add(-maxLogAge-time.Minute))
	other := writeLog(t, dir, "notes.txt", 10, now.Add(-maxLogAge-time.Minute))
	pruneExecLogs(dir, now)
	if !exists(fresh) {
		t.Error("fresh log was removed")
	}
	if exists(stale) {
		t.Error("stale log was kept")
	}
	if !exists(other) {
		t.Error("non-log file was removed")
	}
}

func TestPruneExecLogsByCount(t *testing.T) {
	dir := t.TempDir()
	now := time.Now()
	var paths []string
	for i := range maxKeptLogs + 5 {
		// paths[0] is the newest.
		paths = append(paths, writeLog(t, dir, fmt.Sprintf("%03d.log", i), 1, now.Add(-time.Duration(i)*time.Second)))
	}
	pruneExecLogs(dir, now)
	for i, p := range paths {
		if want := i < maxKeptLogs; exists(p) != want {
			t.Errorf("%s: exists=%v, want %v", filepath.Base(p), !want, want)
		}
	}
}

func TestPruneExecLogsByBytes(t *testing.T) {
	dir := t.TempDir()
	now := time.Now()
	big := maxKeptLogBytes/2 + 1
	newest := writeLog(t, dir, "a.log", big, now.Add(-time.Second))
	older := writeLog(t, dir, "b.log", big, now.Add(-2*time.Second))
	oldest := writeLog(t, dir, "c.log", 1, now.Add(-3*time.Second))
	pruneExecLogs(dir, now)
	if !exists(newest) {
		t.Error("newest log was removed")
	}
	if exists(older) || exists(oldest) {
		t.Error("logs past the byte budget were kept")
	}
}
