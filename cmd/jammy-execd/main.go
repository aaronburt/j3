package main

import (
	"context"
	"errors"
	"log"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"strconv"
	"syscall"
	"time"
)

const (
	defaultSocket    = "/run/jammy/execd.sock"
	defaultSocketGID = 65532
	bootstrapScript  = "/workspace/.jammy-bootstrap.sh"
	bootstrapLog     = "/tmp/jammy-bootstrap.log"
	bootstrapTimeout = 2 * time.Minute
)

func main() {
	socket := os.Getenv("JAMMY_EXEC_SOCKET")
	if socket == "" {
		socket = defaultSocket
	}
	gid := defaultSocketGID
	if v := os.Getenv("JAMMY_SOCKET_GID"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 0 {
			log.Fatalf("JAMMY_SOCKET_GID: invalid gid %q", v)
		}
		gid = n
	}

	if err := os.Remove(socket); err != nil && !errors.Is(err, os.ErrNotExist) {
		log.Fatal(err)
	}
	oldUmask := syscall.Umask(0o077)
	ln, err := net.Listen("unix", socket)
	syscall.Umask(oldUmask)
	if err != nil {
		log.Fatal(err)
	}
	if err := os.Chmod(socket, 0o660); err != nil {
		log.Fatal(err)
	}
	if err := os.Chown(socket, 0, gid); err != nil {
		log.Fatal(err)
	}

	d := newDaemon()
	srv := &http.Server{Handler: d.routes(), ReadHeaderTimeout: 30 * time.Second, IdleTimeout: 60 * time.Second}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
	defer stop()

	go runBootstrap(ctx, d)

	go func() {
		<-ctx.Done()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		srv.Shutdown(shutdownCtx)
		d.killAll()
	}()

	if err := srv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
		log.Fatal(err)
	}
	os.Remove(socket)
}

func runBootstrap(parent context.Context, d *daemon) {
	info, err := os.Lstat(bootstrapScript)
	if err != nil || !info.Mode().IsRegular() || info.Mode()&0o111 == 0 {
		return
	}
	out, err := os.OpenFile(bootstrapLog, os.O_CREATE|os.O_WRONLY|os.O_TRUNC|syscall.O_NOFOLLOW, 0o600)
	if err != nil {
		log.Printf("bootstrap log: %v", err)
		return
	}
	defer out.Close()
	ctx, cancel := context.WithTimeout(parent, bootstrapTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, bootstrapScript)
	cmd.Stdout = out
	cmd.Stderr = out
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := cmd.Start(); err != nil {
		log.Printf("bootstrap: %v", err)
		return
	}
	if d != nil {
		untrack := d.track(cmd.Process.Pid)
		defer untrack()
	}
	if err := cmd.Wait(); err != nil {
		log.Printf("bootstrap: %v", err)
	}
}
