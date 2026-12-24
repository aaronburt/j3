package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"time"

	"github.com/aaronburt/j3/internal/ipc"
)

const aptTimeout = 15 * time.Minute

// aptEnv is all that apt and the packages' own scripts see: nothing the
// workspace user can set.
func aptEnv() []string {
	env := []string{"PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin", "HOME=/root", "DEBIAN_FRONTEND=noninteractive"}
	for _, k := range []string{"HTTP_PROXY", "HTTPS_PROXY", "NO_PROXY", "http_proxy", "https_proxy", "no_proxy"} {
		if v := os.Getenv(k); v != "" {
			env = append(env, k+"="+v)
		}
	}
	return env
}

func aptCommand(ctx context.Context, name string, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Dir = "/"
	cmd.Env = aptEnv()
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	cmd.WaitDelay = 10 * time.Second
	return cmd
}

// unknownPackages returns the names that are not exactly a package apt knows.
// apt-get would otherwise read some of them as patterns matching many.
func unknownPackages(names []string, known []byte) []string {
	have := map[string]bool{}
	for _, line := range strings.Split(string(known), "\n") {
		have[strings.TrimSpace(line)] = true
	}
	var missing []string
	for _, n := range names {
		if !have[n] {
			missing = append(missing, n)
		}
	}
	return missing
}

type streamWriter struct {
	out    *execStream
	stream string
}

func (w streamWriter) Write(p []byte) (int, error) {
	w.out.emit(w.stream, p)
	return len(p), nil
}

// aptInstall installs packages as root. It is the only thing execd does as
// root on request, takes nothing but package names, and only jammy-core can
// open the socket to ask: core has the user approve every call first.
func (d *daemon) aptInstall(w http.ResponseWriter, r *http.Request) {
	var req ipc.AptInstallRequest
	if !decode(w, r, &req) {
		return
	}
	if err := ipc.ValidPackages(req.Packages); err != nil {
		fail(w, http.StatusBadRequest, err)
		return
	}
	d.apt.Lock()
	defer d.apt.Unlock()
	d.runLogged(w, func(out *execStream) {
		// Not tied to the request: killing apt part way leaves dpkg broken.
		ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), aptTimeout)
		defer cancel()
		run := func(args ...string) error {
			cmd := aptCommand(ctx, "/usr/bin/apt-get", args...)
			cmd.Stdout = streamWriter{out, ipc.StreamStdout}
			cmd.Stderr = streamWriter{out, ipc.StreamStderr}
			return cmd.Run()
		}
		finish := func(err error) {
			code := 0
			var exit *exec.ExitError
			switch {
			case errors.As(err, &exit):
				code = exit.ExitCode()
			case err != nil:
				out.final(ipc.ExecChunk{Stream: ipc.StreamError, Data: err.Error()})
				return
			}
			out.final(ipc.ExecChunk{Stream: ipc.StreamExit, ExitCode: &code})
		}
		if err := run("update"); err != nil {
			finish(err)
			return
		}
		var known bytes.Buffer
		list := aptCommand(ctx, "/usr/bin/apt-cache", "pkgnames")
		list.Stdout = &known
		if err := list.Run(); err != nil {
			finish(err)
			return
		}
		if missing := unknownPackages(req.Packages, known.Bytes()); len(missing) > 0 {
			out.final(ipc.ExecChunk{Stream: ipc.StreamError, Data: fmt.Sprintf("no such package: %s", strings.Join(missing, ", "))})
			return
		}
		finish(run(append([]string{"install", "-y", "--no-install-recommends", "--"}, req.Packages...)...))
	})
}
