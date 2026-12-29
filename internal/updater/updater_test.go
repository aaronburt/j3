package updater

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/aaronburt/j3/internal/ipc"
)

const (
	coreRef = "ghcr.io/aaronburt/jammy-core:latest"
	wsRef   = "ghcr.io/aaronburt/jammy-workspace:latest"
)

type fakeImage struct{ version, stack string }

// fakeDocker stands in for the docker CLI: images, the tags pointing at them,
// and which image each of the two containers runs.
type fakeDocker struct {
	t           *testing.T
	images      map[string]fakeImage
	tags        map[string]string // name -> image ID
	running     map[string]string // service -> image ID
	stopped     map[string]bool
	published   map[string]string // what `pull` points tags at
	env         map[string]string // what the compose file sets
	health      map[string]int    // healthcheck code by core image ID
	fail        string            // a command containing this fails
	exitedID    string            // this core image exits as soon as it starts
	exitedState string            // how Docker shows it afterwards, "exited" if empty
	calls       []string
	onUp        func(coreID string)
}

func newFake(t *testing.T) *fakeDocker {
	return &fakeDocker{
		t: t,
		images: map[string]fakeImage{
			"core-old": {"1.40", "1"}, "ws-old": {"1.40", ""},
			"core-new": {"1.41", "1"}, "ws-new": {"1.41", ""},
		},
		tags:      map[string]string{coreRef: "core-old", wsRef: "ws-old"},
		running:   map[string]string{coreService: "core-old", workspaceService: "ws-old"},
		stopped:   map[string]bool{},
		published: map[string]string{coreRef: "core-new", wsRef: "ws-new"},
		env:       map[string]string{"JAMMY_MASTER_KEY": "k$$ey"},
		health:    map[string]int{},
	}
}

func (f *fakeDocker) run(_ context.Context, args ...string) (Result, error) {
	line := strings.Join(args, " ")
	f.calls = append(f.calls, line)
	if f.fail != "" && strings.Contains(line, f.fail) {
		return Result{Code: 1, Stderr: "boom"}, nil
	}
	out := func(v any) (Result, error) {
		raw, _ := json.Marshal(v)
		return Result{Stdout: raw}, nil
	}
	switch args[0] {
	case "container":
		service := args[2]
		ref := coreRef
		if service == workspaceService {
			ref = wsRef
		}
		status, restarts := "running", 0
		if service == coreService && f.running[service] == f.exitedID {
			switch f.exitedState {
			case "restarted": // the restart policy has started it again
				restarts = 1
			case "":
				status = "exited"
			default:
				status = f.exitedState
			}
		}
		return out([]any{map[string]any{"Image": f.running[service], "State": map[string]any{"Status": status}, "RestartCount": restarts, "Config": map[string]any{
			"Image":  ref,
			"Env":    []string{"JAMMY_MASTER_KEY=k$ey", "PATH=/bin"},
			"Labels": map[string]string{"com.docker.compose.project": "jammy"},
		}}})
	case "image":
		switch args[1] {
		case "inspect":
			id := args[2]
			if to, ok := f.tags[id]; ok {
				id = to
			}
			img := f.images[id]
			return out([]any{map[string]any{"Id": id, "Config": map[string]any{
				"Labels": map[string]string{versionLabel: img.version, stackLabel: img.stack},
			}}})
		case "tag":
			f.tags[args[3]] = args[2]
			return Result{}, nil
		case "rm":
			delete(f.images, args[2])
			return Result{}, nil
		}
	case "compose":
		rest := args[5:]
		switch rest[0] {
		case "config":
			return out(map[string]any{"services": map[string]any{
				coreService:      map[string]any{"image": coreRef, "environment": f.env},
				workspaceService: map[string]any{"image": wsRef},
			}})
		case "pull":
			for ref, id := range f.published {
				f.tags[ref] = id
			}
			return Result{}, nil
		case "stop":
			for _, s := range rest[1:] {
				f.stopped[s] = true
			}
			return Result{}, nil
		case "up":
			f.running[coreService], f.running[workspaceService] = f.tags[coreRef], f.tags[wsRef]
			f.stopped = map[string]bool{}
			if f.onUp != nil {
				f.onUp(f.running[coreService])
			}
			return Result{}, nil
		case "exec":
			if f.stopped[coreService] {
				return Result{Code: ipc.HealthDown}, nil
			}
			return Result{Code: f.health[f.running[coreService]]}, nil
		}
	}
	f.t.Fatalf("unexpected docker %s", line)
	return Result{}, errors.New("unexpected")
}

func newUpdater(t *testing.T, f *fakeDocker) *Updater {
	t.Helper()
	u := &Updater{
		Docker: f.run, DataDir: t.TempDir(), BackupDir: t.TempDir(), ProjectDir: "/project",
		HealthTimeout: 100 * time.Millisecond, HealthInterval: time.Millisecond,
	}
	if err := u.Open(); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(u.DataDir, "jammy.db"), "before")
	return u
}

func write(t *testing.T, path, body string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

func read(t *testing.T, path string) string {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func update(t *testing.T, u *Updater) ipc.UpdateStatus {
	t.Helper()
	if _, ok := u.Start(); !ok {
		t.Fatal("did not start")
	}
	u.Wait()
	s := u.Status()
	if s.Phase != ipc.UpdateIdle {
		t.Fatalf("phase %s after the update", s.Phase)
	}
	return s
}

func (f *fakeDocker) called(fragment string) bool {
	return slices.ContainsFunc(f.calls, func(c string) bool { return strings.Contains(c, fragment) })
}

func TestUpdate(t *testing.T) {
	f := newFake(t)
	u := newUpdater(t, f)
	s := update(t, u)
	if s.Result != ipc.UpdateUpdated || s.From != "1.40" || s.To != "1.41" {
		t.Fatalf("status %+v", s)
	}
	if f.running[coreService] != "core-new" || f.running[workspaceService] != "ws-new" {
		t.Fatalf("running %v", f.running)
	}
	if got := read(t, filepath.Join(u.backupPath(), "jammy.db")); got != "before" {
		t.Fatalf("backup holds %q", got)
	}
	if f.tags["ghcr.io/aaronburt/jammy-core:jammy-previous"] != "core-old" {
		t.Fatalf("the old image was not kept: %v", f.tags)
	}
	// Only the two Jammy services are ever touched: never the updater itself.
	for _, c := range f.calls {
		if strings.Contains(c, " up ") && !strings.HasSuffix(c, "--no-deps --no-build --pull never jammy-core jammy-workspace") {
			t.Fatalf("up: %s", c)
		}
	}
}

func TestNothingToDo(t *testing.T) {
	for name, published := range map[string]string{"same image": "core-old", "older release": "core-older"} {
		t.Run(name, func(t *testing.T) {
			f := newFake(t)
			f.images["core-older"] = fakeImage{"1.9", "1"}
			f.published[coreRef] = published
			s := update(t, newUpdater(t, f))
			if s.Result != ipc.UpdateUpToDate {
				t.Fatalf("status %+v", s)
			}
			if f.called(" stop ") || f.tags[coreRef] != "core-old" || f.tags[wsRef] != "ws-old" {
				t.Fatalf("something changed: %v %v", f.calls, f.tags)
			}
		})
	}
}

func TestRefusals(t *testing.T) {
	for name, tc := range map[string]struct {
		setup func(*fakeDocker)
		want  string
	}{
		"settings differ":        {func(f *fakeDocker) { f.env["JAMMY_MASTER_KEY"] = "other"; f.env["OPENAI_API_KEY"] = "x" }, "JAMMY_MASTER_KEY, OPENAI_API_KEY"},
		"needs new compose file": {func(f *fakeDocker) { f.images["core-new"] = fakeImage{"1.41", "2"} }, "changes docker-compose.yml"},
		"half published":         {func(f *fakeDocker) { f.published[wsRef] = "ws-old" }, "still being published"},
		"built from source":      {func(f *fakeDocker) { f.images["core-old"] = fakeImage{"dev", "1"} }, "built from source"},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFake(t)
			tc.setup(f)
			s := update(t, newUpdater(t, f))
			if s.Result != ipc.UpdateRefused || !strings.Contains(s.Message, tc.want) {
				t.Fatalf("status %+v", s)
			}
			if strings.Contains(s.Message, "k$ey") || strings.Contains(s.Message, "other") {
				t.Fatalf("message leaks a value: %s", s.Message)
			}
			if f.called(" stop ") || f.tags[coreRef] != "core-old" || f.tags[wsRef] != "ws-old" {
				t.Fatalf("something changed: %v %v", f.calls, f.tags)
			}
		})
	}
}

func TestTagOf(t *testing.T) {
	for ref, want := range map[string]string{
		coreRef: "latest", "ghcr.io/a/b:1.40": "1.40", "localhost:5000/b": "latest", "a/b@sha256:abc": "sha256:abc",
	} {
		if got := tagOf(ref); got != want {
			t.Errorf("tagOf(%q) = %q, want %q", ref, got, want)
		}
	}
	if repoOf("localhost:5000/jammy-core") != "localhost:5000/jammy-core" || repoOf(coreRef) != "ghcr.io/aaronburt/jammy-core" {
		t.Error("repoOf")
	}
	if !Newer("1.10", "1.9") || !Newer("v2.0", "1.40") || Newer("1.40", "1.40") || Newer("", "1.0") || Newer("1.41", "dev") {
		t.Error("Newer")
	}
}

// A core that has exited is not waited for, whether or not Docker's restart
// policy has started it again.
func TestRollbackOfExitedCore(t *testing.T) {
	for _, state := range []string{"exited", "restarting", "restarted"} {
		t.Run(state, func(t *testing.T) {
			f := newFake(t)
			f.health["core-new"], f.exitedID, f.exitedState = ipc.HealthDown, "core-new", state
			u := newUpdater(t, f)
			u.HealthTimeout = time.Minute
			begun := time.Now()
			if s := update(t, u); s.Result != ipc.UpdateRolledBack {
				t.Fatalf("status %+v", s)
			}
			if time.Since(begun) > 10*time.Second {
				t.Fatal("waited for a container that had exited")
			}
		})
	}
}

// The new release changes the data and then does not come up.
func TestRollback(t *testing.T) {
	f := newFake(t)
	f.health["core-new"] = ipc.HealthDown
	u := newUpdater(t, f)
	f.onUp = func(id string) {
		if id == "core-new" {
			write(t, filepath.Join(u.DataDir, "jammy.db"), "migrated")
			write(t, filepath.Join(u.DataDir, "jammy.db-wal"), "new")
		}
	}
	s := update(t, u)
	if s.Result != ipc.UpdateRolledBack {
		t.Fatalf("status %+v", s)
	}
	if f.running[coreService] != "core-old" || f.running[workspaceService] != "ws-old" || f.tags[coreRef] != "core-old" {
		t.Fatalf("running %v tags %v", f.running, f.tags)
	}
	if got := read(t, filepath.Join(u.DataDir, "jammy.db")); got != "before" {
		t.Fatalf("data holds %q", got)
	}
	if _, err := os.Stat(filepath.Join(u.DataDir, "jammy.db-wal")); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("a file the new release made is still there: %v", err)
	}
}

func TestWorkspaceHealth(t *testing.T) {
	// A workspace the update broke counts against it.
	f := newFake(t)
	f.health["core-new"] = ipc.HealthDegraded
	if s := update(t, newUpdater(t, f)); s.Result != ipc.UpdateRolledBack {
		t.Fatalf("status %+v", s)
	}
	// One that was already unreachable does not.
	f = newFake(t)
	f.health["core-old"], f.health["core-new"] = ipc.HealthDegraded, ipc.HealthDegraded
	if s := update(t, newUpdater(t, f)); s.Result != ipc.UpdateUpdated {
		t.Fatalf("status %+v", s)
	}
}

func TestFailuresBeforeTheSwap(t *testing.T) {
	for _, fail := range []string{" pull ", " stop "} {
		f := newFake(t)
		f.fail = fail
		s := update(t, newUpdater(t, f))
		if s.Result != ipc.UpdateFailed || !strings.Contains(s.Message, "boom") {
			t.Fatalf("%s: status %+v", fail, s)
		}
		if f.running[coreService] != "core-old" || f.tags[coreRef] != "core-old" || f.tags[wsRef] != "ws-old" {
			t.Fatalf("%s: running %v tags %v", fail, f.running, f.tags)
		}
	}
}

// If the data cannot be put back, the backup must survive later attempts.
func TestKeepsBackupWhenRestoreFails(t *testing.T) {
	f := newFake(t)
	f.health["core-new"] = ipc.HealthDown
	u := newUpdater(t, f)
	f.onUp = func(string) {
		// The rollback's stop fails, so restoring is not safe.
		f.fail = " stop "
	}
	if s := update(t, u); s.Result != ipc.UpdateFailed {
		t.Fatalf("status %+v", s)
	}
	f.fail, f.onUp = "", nil
	write(t, filepath.Join(u.DataDir, "jammy.db"), "broken")
	if s := update(t, u); s.Result != ipc.UpdateRefused {
		t.Fatalf("status %+v", s)
	}
	if got := read(t, filepath.Join(u.backupPath(), "jammy.db")); got != "before" {
		t.Fatalf("backup holds %q", got)
	}
}

// The server restarts while the new release is being checked.
func TestRecover(t *testing.T) {
	f := newFake(t)
	u := newUpdater(t, f)
	write(t, filepath.Join(u.DataDir, "jammy.db"), "migrated")
	if err := os.Mkdir(u.backupPath(), 0o700); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(u.backupPath(), "jammy.db"), "before")
	f.tags[coreRef], f.tags[wsRef] = "core-new", "ws-new"
	f.running[coreService], f.running[workspaceService] = "core-new", "ws-new"
	u.update(func(s *state) {
		s.Status.Phase = ipc.UpdateChecking
		s.Job = &job{
			Project:     "jammy",
			Core:        target{Ref: coreRef, OldID: "core-old"},
			Workspace:   target{Ref: wsRef, OldID: "ws-old"},
			BackupReady: true,
		}
	})

	again := &Updater{
		Docker: f.run, DataDir: u.DataDir, BackupDir: u.BackupDir, ProjectDir: "/project",
		HealthTimeout: time.Second, HealthInterval: time.Millisecond,
	}
	if err := again.Open(); err != nil {
		t.Fatal(err)
	}
	if _, ok := again.Start(); ok {
		t.Fatal("started over an unfinished update")
	}
	again.Recover(context.Background())
	if s := again.Status(); s.Result != ipc.UpdateRolledBack || s.Phase != ipc.UpdateIdle {
		t.Fatalf("status %+v", s)
	}
	if f.running[coreService] != "core-old" || read(t, filepath.Join(u.DataDir, "jammy.db")) != "before" {
		t.Fatalf("running %v", f.running)
	}
}

func TestBackupKeepsModesAndLinks(t *testing.T) {
	src, dst := t.TempDir(), filepath.Join(t.TempDir(), "data")
	if err := os.MkdirAll(filepath.Join(src, "skills"), 0o750); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(src, "skills", "a.md"), "a")
	if err := os.Symlink("/etc/passwd", filepath.Join(src, "link")); err != nil {
		t.Fatal(err)
	}
	if err := backup(src, dst); err != nil {
		t.Fatal(err)
	}
	out := t.TempDir()
	write(t, filepath.Join(out, "stale"), "x")
	if err := restore(dst, out); err != nil {
		t.Fatal(err)
	}
	if got := read(t, filepath.Join(out, "skills", "a.md")); got != "a" {
		t.Fatalf("got %q", got)
	}
	if info, _ := os.Stat(filepath.Join(out, "skills")); info.Mode().Perm() != 0o750 {
		t.Fatalf("mode %v", info.Mode())
	}
	if link, err := os.Readlink(filepath.Join(out, "link")); err != nil || link != "/etc/passwd" {
		t.Fatalf("link %q %v", link, err)
	}
	if _, err := os.Stat(filepath.Join(out, "stale")); !errors.Is(err, fs.ErrNotExist) {
		t.Fatal("restore left a file behind")
	}
	// A missing backup must not empty the data.
	if err := restore(filepath.Join(t.TempDir(), "none"), out); err == nil {
		t.Fatal("restored from nothing")
	}
	if got := read(t, filepath.Join(out, "skills", "a.md")); got != "a" {
		t.Fatalf("got %q", got)
	}
}

func TestHandlerTakesNoInput(t *testing.T) {
	f := newFake(t)
	f.published = map[string]string{}
	u := newUpdater(t, f)
	h := u.Handler()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("POST", "/update?image=evil", strings.NewReader(`{"image":"evil","version":"0.1"}`)))
	if rec.Code != 202 {
		t.Fatalf("code %d", rec.Code)
	}
	u.Wait()
	if f.called("evil") || f.called("0.1") {
		t.Fatalf("the request reached docker: %v", f.calls)
	}
	for _, path := range []string{"/", "/exec", "/containers/json"} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest("POST", path, nil))
		if rec.Code != 404 {
			t.Errorf("POST %s = %d", path, rec.Code)
		}
	}
}
