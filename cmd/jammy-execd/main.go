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
)

func main() {
	socket := os.Getenv("JAMMY_EXEC_SOCKET")
	if socket == "" {
		socket = defaultSocket
	}
	gid := defaultSocketGID
	if v := os.Getenv("JAMMY_SOCKET_GID"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil {
			log.Fatalf("JAMMY_SOCKET_GID: %v", err)
		}
		gid = n
	}

	if err := os.Remove(socket); err != nil && !errors.Is(err, os.ErrNotExist) {
		log.Fatal(err)
	}
	ln, err := net.Listen("unix", socket)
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
	srv := &http.Server{Handler: d.routes()}

	go runBootstrap()

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
	defer stop()
	go func() {
		<-ctx.Done()
		d.killAll()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		srv.Shutdown(shutdownCtx)
	}()

	if err := srv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
		log.Fatal(err)
	}
	os.Remove(socket)
}

func runBootstrap() {
	info, err := os.Stat(bootstrapScript)
	if err != nil || info.Mode()&0o111 == 0 {
		return
	}
	out, err := os.OpenFile(bootstrapLog, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
	if err != nil {
		log.Printf("bootstrap log: %v", err)
		return
	}
	defer out.Close()
	cmd := exec.Command(bootstrapScript)
	cmd.Stdout = out
	cmd.Stderr = out
	if err := cmd.Run(); err != nil {
		log.Printf("bootstrap: %v", err)
	}
}
