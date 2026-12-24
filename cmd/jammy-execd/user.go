package main

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"io/fs"
	"log"
	"net/http"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"strconv"
	"syscall"
)

// account is the unprivileged user that commands, terminals and file tools run
// as. execd itself stays root, so that it can install packages and so that the
// user cannot replace it or answer for it on its socket.
type account struct {
	uid, gid uint32
	name     string
	home     string
}

const (
	asUserArg = "as-user"
	reapArg   = "reap"
	// A file read returns at most maxReadBytesLimit, or that as JSON text.
	maxHelperOutput = 64 << 20
)

func lookupAccount(name string) (*account, error) {
	u, err := user.Lookup(name)
	if err != nil {
		return nil, err
	}
	uid, err := strconv.ParseUint(u.Uid, 10, 32)
	if err != nil {
		return nil, err
	}
	gid, err := strconv.ParseUint(u.Gid, 10, 32)
	if err != nil {
		return nil, err
	}
	if uid == 0 {
		return nil, fmt.Errorf("%s is root", name)
	}
	return &account{uid: uint32(uid), gid: uint32(gid), name: name, home: u.HomeDir}, nil
}

// apply makes cmd run as the account, with no supplementary groups. A nil
// account leaves cmd as execd's own user, for development and tests.
func (a *account) apply(cmd *exec.Cmd) {
	if a == nil {
		return
	}
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	cmd.SysProcAttr.Credential = &syscall.Credential{Uid: a.uid, Gid: a.gid}
	if cmd.Env == nil {
		cmd.Env = os.Environ()
	}
	// Last one wins, so these override execd's own.
	cmd.Env = append(cmd.Env, "HOME="+a.home, "USER="+a.name, "LOGNAME="+a.name, "SHELL=/bin/bash")
}

// helper runs execd again as the account, to do one thing with its rights.
func (a *account) helper(ctx context.Context, args ...string) (*exec.Cmd, error) {
	self, err := os.Executable()
	if err != nil {
		return nil, err
	}
	cmd := exec.CommandContext(ctx, self, args...)
	a.apply(cmd)
	return cmd, nil
}

// asUser serves a file request in a process running as the account, so the
// kernel decides what it may touch.
func (d *daemon) asUser(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if d.user == nil {
			next(w, r)
			return
		}
		cmd, err := d.user.helper(r.Context(), asUserArg, r.URL.Path)
		if err != nil {
			fail(w, http.StatusInternalServerError, err)
			return
		}
		cmd.Stdin = http.MaxBytesReader(w, r.Body, maxBodyBytes)
		stdout, err := cmd.StdoutPipe()
		if err != nil {
			fail(w, http.StatusInternalServerError, err)
			return
		}
		if err := cmd.Start(); err != nil {
			fail(w, http.StatusInternalServerError, err)
			return
		}
		out, readErr := io.ReadAll(io.LimitReader(stdout, maxHelperOutput))
		// Anything past the limit would leave the helper blocked.
		io.Copy(io.Discard, stdout)
		waitErr := cmd.Wait()
		status, contentType, body, ok := parseHelperOutput(out)
		if readErr != nil || waitErr != nil || !ok {
			fail(w, http.StatusInternalServerError, fmt.Errorf("file helper failed"))
			return
		}
		w.Header().Set("Content-Type", contentType)
		w.WriteHeader(status)
		w.Write(body)
	}
}

// helperResponse collects a handler's reply for the helper to print as a
// status line, a content type line and the body.
type helperResponse struct {
	header http.Header
	status int
	body   bytes.Buffer
}

func (h *helperResponse) Header() http.Header         { return h.header }
func (h *helperResponse) WriteHeader(status int)      { h.status = status }
func (h *helperResponse) Write(p []byte) (int, error) { return h.body.Write(p) }

func parseHelperOutput(out []byte) (status int, contentType string, body []byte, ok bool) {
	line, rest, found := bytes.Cut(out, []byte("\n"))
	if !found {
		return 0, "", nil, false
	}
	kind, body, found := bytes.Cut(rest, []byte("\n"))
	if !found {
		return 0, "", nil, false
	}
	status, err := strconv.Atoi(string(line))
	if err != nil || status < 200 || status > 599 {
		return 0, "", nil, false
	}
	return status, string(kind), body, true
}

// serveOne is the helper's side of asUser: one request from in, one reply to out.
func serveOne(d *daemon, path string, in io.Reader, out io.Writer) error {
	req, err := http.NewRequest(http.MethodPost, "http://execd"+path, io.NopCloser(in))
	if err != nil {
		return err
	}
	res := &helperResponse{header: http.Header{}, status: http.StatusOK}
	d.routes().ServeHTTP(res, req)
	if _, err := fmt.Fprintf(out, "%d\n%s\n", res.status, res.header.Get("Content-Type")); err != nil {
		return err
	}
	_, err = out.Write(res.body.Bytes())
	return err
}

// handOver gives the account everything under root that it does not own, such
// as files left by a release that ran commands as root. It follows no symlinks,
// deletes nothing and is safe to run on every start. Changing an owner also
// clears setuid and setgid bits.
func handOver(root string, a *account) {
	changed, failed := 0, 0
	filepath.WalkDir(root, func(path string, e fs.DirEntry, err error) error {
		if err != nil {
			failed++
			return nil
		}
		info, err := e.Info()
		if err != nil {
			failed++
			return nil
		}
		if st, ok := info.Sys().(*syscall.Stat_t); ok && st.Uid == a.uid && st.Gid == a.gid {
			return nil
		}
		if err := os.Lchown(path, int(a.uid), int(a.gid)); err != nil {
			failed++
			return nil
		}
		changed++
		return nil
	})
	if changed > 0 || failed > 0 {
		log.Printf("gave %s %d files under %s (%d failed)", a.name, changed, root, failed)
	}
}
