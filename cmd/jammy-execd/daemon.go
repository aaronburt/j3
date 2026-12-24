package main

import (
	"encoding/json"
	"net/http"
	"sync"
	"syscall"
	"time"

	"github.com/aaronburt/j3/internal/ipc"
)

type daemon struct {
	started time.Time
	mu      sync.Mutex
	running map[int]struct{}
	ptys    *ptyRegistry
	user    *account
	logDir  string
	apt     sync.Mutex
}

func newDaemon() *daemon {
	return &daemon{started: time.Now(), running: map[int]struct{}{}, ptys: newPTYRegistry(defaultPTYDir()), logDir: outputDir}
}

func (d *daemon) routes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /health", d.health)
	mux.HandleFunc("POST /exec", d.exec)
	mux.HandleFunc("POST /fs/read", d.asUser(d.fsRead))
	mux.HandleFunc("POST /fs/read-bytes", d.asUser(d.fsReadBytes))
	mux.HandleFunc("POST /fs/write", d.asUser(d.fsWrite))
	mux.HandleFunc("POST /fs/patch", d.asUser(d.fsPatch))
	mux.HandleFunc("POST /fs/search", d.asUser(d.fsSearch))
	mux.HandleFunc("POST /apt/install", d.aptInstall)
	mux.HandleFunc("GET /pty/{id}", d.pty)
	return mux
}

func (d *daemon) health(w http.ResponseWriter, r *http.Request) {
	var st syscall.Statfs_t
	var free uint64
	if err := syscall.Statfs("/workspace", &st); err == nil {
		free = st.Bavail * uint64(st.Bsize)
	}
	writeJSON(w, http.StatusOK, ipc.HealthResponse{
		Status:        "ok",
		UptimeSec:     int64(time.Since(d.started).Seconds()),
		DiskFreeBytes: free,
		ActivePTYs:    d.ptys.count(),
	})
}

func (d *daemon) track(pgid int) func() {
	d.mu.Lock()
	d.running[pgid] = struct{}{}
	d.mu.Unlock()
	return func() {
		d.mu.Lock()
		delete(d.running, pgid)
		d.mu.Unlock()
	}
}

func (d *daemon) killAll() {
	d.mu.Lock()
	for pgid := range d.running {
		syscall.Kill(-pgid, syscall.SIGKILL)
	}
	d.mu.Unlock()
	d.ptys.killAll()
}

const maxBodyBytes = 64 << 20

func decode(w http.ResponseWriter, r *http.Request, v any) bool {
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBodyBytes))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		writeJSON(w, http.StatusBadRequest, ipc.ErrorResponse{Error: err.Error()})
		return false
	}
	return true
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v)
}
