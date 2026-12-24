// jammy-updater is the optional helper that updates Jammy. It has the Docker
// socket and no network, and listens on a unix socket that only jammy-core
// shares. See internal/updater.
package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"syscall"
	"time"

	"github.com/aaronburt/j3/internal/updater"
)

const (
	socketPath = "/run/jammy-update/updater.sock"
	// coreGID is jammy-core's group in its distroless image.
	coreGID = 65532
	// maxOutput caps what is kept from each docker command.
	maxOutput = 4 << 20
)

type capped struct{ bytes.Buffer }

func (c *capped) Write(p []byte) (int, error) {
	if room := maxOutput - c.Len(); room > 0 {
		c.Buffer.Write(p[:min(room, len(p))])
	}
	return len(p), nil
}

func docker(ctx context.Context, args ...string) (updater.Result, error) {
	var stdout, stderr capped
	cmd := exec.CommandContext(ctx, "docker", args...)
	cmd.Stdout, cmd.Stderr = io.Writer(&stdout), io.Writer(&stderr)
	cmd.WaitDelay = 10 * time.Second
	err := cmd.Run()
	res := updater.Result{Stdout: stdout.Bytes(), Stderr: stderr.String()}
	var exit *exec.ExitError
	switch {
	case ctx.Err() != nil:
		return res, ctx.Err()
	case errors.As(err, &exit):
		res.Code = exit.ExitCode()
	case err != nil:
		return res, err
	}
	return res, nil
}

func env(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

func main() {
	// Compose reads the project from its working directory.
	project := env("JAMMY_PROJECT_DIR", "/project")
	if err := os.Chdir(project); err != nil {
		log.Fatal(err)
	}
	u := &updater.Updater{
		Docker:         docker,
		DataDir:        env("JAMMY_DATA_DIR", "/data"),
		BackupDir:      env("JAMMY_BACKUP_DIR", "/backup"),
		ProjectDir:     project,
		HealthTimeout:  2 * time.Minute,
		HealthInterval: 3 * time.Second,
	}
	if err := u.Open(); err != nil {
		log.Fatal(err)
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
	defer stop()

	path := env("JAMMY_UPDATER_SOCKET", socketPath)
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		log.Fatal(err)
	}
	ln, err := net.Listen("unix", path)
	if err != nil {
		log.Fatal(err)
	}
	if err := os.Chown(path, -1, coreGID); err != nil {
		log.Fatal(err)
	}
	if err := os.Chmod(path, 0o660); err != nil {
		log.Fatal(err)
	}
	srv := &http.Server{Handler: u.Handler(), ReadHeaderTimeout: 10 * time.Second, IdleTimeout: time.Minute}
	go func() {
		<-ctx.Done()
		shutdown, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		srv.Shutdown(shutdown)
	}()
	log.Printf("updater listening on %s", path)
	// Undoes an interrupted update while answering status requests. Until it
	// is done the phase is not idle, so no new update can start.
	go u.Recover(context.WithoutCancel(ctx))
	if err := srv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
		log.Fatal(err)
	}
}
