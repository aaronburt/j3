// Package updater replaces the jammy-core and jammy-workspace containers with
// the newest release, and puts the old ones and their data back if the new ones
// do not come up.
//
// It holds the Docker socket, so it takes no input from anyone: the images,
// services and paths all come from the operator's compose file, and the only
// request is "update".
package updater

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/aaronburt/j3/internal/ipc"
)

const (
	coreService      = "jammy-core"
	workspaceService = "jammy-workspace"

	versionLabel = "io.jammy.version"
	// stackLabel is bumped when a release needs a new docker-compose.yml,
	// which pulling images cannot deliver.
	stackLabel = "io.jammy.stack"
	// previousTag keeps the replaced images from being pruned.
	previousTag = "jammy-previous"

	pullTimeout    = 30 * time.Minute
	commandTimeout = 5 * time.Minute
)

// Result is one finished docker command.
type Result struct {
	Stdout []byte
	Stderr string
	Code   int
}

// Runner runs the docker CLI. The error is for a command that did not run or
// was cut off; a command that ran and failed reports it in Code.
type Runner func(ctx context.Context, args ...string) (Result, error)

type Updater struct {
	Docker     Runner
	DataDir    string // jammy-core's data volume
	BackupDir  string // one backup and the state file
	ProjectDir string // the folder with docker-compose.yml, read-only

	HealthTimeout  time.Duration
	HealthInterval time.Duration

	mu    sync.Mutex
	state state
	done  chan struct{}
}

type target struct {
	Ref   string `json:"ref"`    // image name the compose file uses
	OldID string `json:"old_id"` // image running before the update
}

type job struct {
	Project   string `json:"project"`
	Core      target `json:"core"`
	Workspace target `json:"workspace"`
	// Health is what the old core reported, so that a workspace which was
	// already unreachable does not count against the new release.
	Health int `json:"health"`
	// BackupReady means the data may have been changed by the new core and
	// the backup should replace it on rollback.
	BackupReady bool `json:"backup_ready"`
}

type state struct {
	Status ipc.UpdateStatus `json:"status"`
	Job    *job             `json:"job,omitempty"`
	// Previous holds the images the last successful update replaced.
	Previous []string `json:"previous,omitempty"`
	// KeepBackup is set when the data could not be put back. The backup is
	// then the only good copy, so no later update may replace it.
	KeepBackup bool `json:"keep_backup,omitempty"`
}

// refusal ends an update before anything was stopped.
type refusal struct{ message string }

func (r refusal) Error() string { return r.message }

func refuse(format string, args ...any) error { return refusal{fmt.Sprintf(format, args...)} }

// Open loads the state left by the last run. Call Recover before serving.
func (u *Updater) Open() error {
	if err := os.MkdirAll(u.BackupDir, 0o700); err != nil {
		return err
	}
	u.state = state{Status: ipc.UpdateStatus{Phase: ipc.UpdateIdle}}
	raw, err := os.ReadFile(u.statePath())
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if err := json.Unmarshal(raw, &u.state); err != nil {
		return fmt.Errorf("%s: %w", u.statePath(), err)
	}
	return nil
}

func (u *Updater) statePath() string { return filepath.Join(u.BackupDir, "state.json") }

func (u *Updater) backupPath() string { return filepath.Join(u.BackupDir, "data") }

// Status is the current or last update.
func (u *Updater) Status() ipc.UpdateStatus {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.state.Status
}

// Start begins an update and returns at once. It reports false if one is
// already running.
func (u *Updater) Start() (ipc.UpdateStatus, bool) {
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.state.Status.Phase != ipc.UpdateIdle {
		return u.state.Status, false
	}
	u.state.Status = ipc.UpdateStatus{Phase: ipc.UpdatePreparing, StartedAt: time.Now().Unix()}
	u.state.Job = nil
	u.saveLocked()
	done := make(chan struct{})
	u.done = done
	go func() {
		defer close(done)
		u.run(context.Background())
	}()
	return u.state.Status, true
}

// Wait blocks until the update started by Start has ended.
func (u *Updater) Wait() {
	u.mu.Lock()
	done := u.done
	u.mu.Unlock()
	if done != nil {
		<-done
	}
}

func (u *Updater) saveLocked() {
	raw, err := json.Marshal(u.state)
	if err == nil {
		tmp := u.statePath() + ".tmp"
		if err = os.WriteFile(tmp, raw, 0o600); err == nil {
			err = os.Rename(tmp, u.statePath())
		}
	}
	if err != nil {
		log.Printf("save state: %v", err)
	}
}

func (u *Updater) update(change func(*state)) {
	u.mu.Lock()
	defer u.mu.Unlock()
	change(&u.state)
	u.saveLocked()
}

func (u *Updater) phase(p ipc.UpdatePhase) {
	log.Printf("update: %s", p)
	u.update(func(s *state) { s.Status.Phase = p })
}

func (u *Updater) finish(result ipc.UpdateResult, message string) {
	log.Printf("update %s: %s", result, message)
	u.update(func(s *state) {
		s.Status.Phase = ipc.UpdateIdle
		s.Status.Result = result
		s.Status.Message = message
		s.Status.FinishedAt = time.Now().Unix()
		s.Job = nil
	})
}

// docker runs a command that has to succeed.
func (u *Updater) docker(ctx context.Context, timeout time.Duration, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	res, err := u.Docker(ctx, args...)
	if err != nil {
		return nil, fmt.Errorf("docker %s: %w", summary(args), err)
	}
	if res.Code != 0 {
		return nil, fmt.Errorf("docker %s: %s", summary(args), lastLine(res.Stderr))
	}
	return res.Stdout, nil
}

func summary(args []string) string {
	if len(args) > 0 && args[0] == "compose" {
		// Skip the project flags.
		for i, a := range args {
			if i > 0 && !strings.HasPrefix(a, "-") && !strings.HasPrefix(args[i-1], "-") {
				return "compose " + a
			}
		}
	}
	return strings.Join(args[:min(2, len(args))], " ")
}

func lastLine(s string) string {
	lines := strings.Split(strings.TrimSpace(s), "\n")
	line := strings.TrimSpace(lines[len(lines)-1])
	if len(line) > 300 {
		line = line[:300]
	}
	if line == "" {
		return "failed"
	}
	return line
}

func (u *Updater) composeArgs(project string, args ...string) []string {
	return append([]string{"compose", "--project-directory", u.ProjectDir, "-p", project}, args...)
}

func (u *Updater) compose(ctx context.Context, timeout time.Duration, j *job, args ...string) ([]byte, error) {
	return u.docker(ctx, timeout, u.composeArgs(j.Project, args...)...)
}

// up recreates whichever of the two containers no longer matches its image,
// never building, pulling or touching another service.
func (u *Updater) up(ctx context.Context, j *job, extra ...string) error {
	args := []string{"up", "-d", "--no-deps", "--no-build", "--pull", "never"}
	args = append(append(args, extra...), coreService, workspaceService)
	_, err := u.compose(ctx, commandTimeout, j, args...)
	return err
}

type container struct {
	Image  string // image ID
	Config struct {
		Image  string // image name
		Env    []string
		Labels map[string]string
	}
	State        struct{ Status string }
	RestartCount int
}

type image struct {
	ID     string `json:"Id"`
	Config struct {
		Labels map[string]string
	}
}

func inspect[T any](ctx context.Context, u *Updater, args ...string) (T, error) {
	var out []T
	var zero T
	raw, err := u.docker(ctx, commandTimeout, args...)
	if err != nil {
		return zero, err
	}
	if err := json.Unmarshal(raw, &out); err != nil || len(out) != 1 {
		return zero, fmt.Errorf("docker %s: unexpected output", summary(args))
	}
	return out[0], nil
}

func (u *Updater) container(ctx context.Context, name string) (container, error) {
	return inspect[container](ctx, u, "container", "inspect", name)
}

func (u *Updater) image(ctx context.Context, ref string) (image, error) {
	return inspect[image](ctx, u, "image", "inspect", ref)
}

// prepare reads what is running and checks that recreating it from the compose
// file would change nothing but the images.
func (u *Updater) prepare(ctx context.Context) (*job, error) {
	u.mu.Lock()
	keep := u.state.KeepBackup
	u.mu.Unlock()
	if keep {
		return nil, refuse("an earlier update could not put your data back. Restore it from the jammy_backup volume, then delete state.json there")
	}
	core, err := u.container(ctx, coreService)
	if err != nil {
		return nil, err
	}
	workspace, err := u.container(ctx, workspaceService)
	if err != nil {
		return nil, err
	}
	j := &job{Project: core.Config.Labels["com.docker.compose.project"]}
	if j.Project == "" {
		return nil, refuse("jammy-core was not started by Docker Compose, so update it by hand")
	}

	raw, err := u.compose(ctx, commandTimeout, j, "config", "--format", "json")
	if err != nil {
		return nil, err
	}
	var file struct {
		Services map[string]struct {
			Image       string             `json:"image"`
			Environment map[string]*string `json:"environment"`
		} `json:"services"`
	}
	if err := json.Unmarshal(raw, &file); err != nil {
		return nil, errors.New("could not read the compose file")
	}

	for name, running := range map[string]container{coreService: core, workspaceService: workspace} {
		service, ok := file.Services[name]
		if !ok {
			return nil, refuse("the compose file has no %s service", name)
		}
		ref := running.Config.Image
		if service.Image != ref {
			return nil, refuse("%s runs %s but the compose file now says %s. Run `docker compose up -d` on the server first", name, ref, service.Image)
		}
		if tag := tagOf(ref); tag != "latest" {
			return nil, refuse("Jammy is pinned to %q. Remove JAMMY_VERSION from .env to update from here", tag)
		}
		if changed := changedEnv(service.Environment, running.Config.Env); len(changed) > 0 {
			return nil, refuse("%s runs with different settings than .env and docker-compose.yml give (%s). Run `docker compose up -d` on the server first", name, strings.Join(changed, ", "))
		}
	}
	j.Core = target{Ref: core.Config.Image, OldID: core.Image}
	j.Workspace = target{Ref: workspace.Config.Image, OldID: workspace.Image}
	return j, nil
}

func tagOf(ref string) string {
	if strings.Contains(ref, "@") {
		return ref[strings.Index(ref, "@")+1:]
	}
	name := ref[strings.LastIndex(ref, "/")+1:]
	if _, tag, ok := strings.Cut(name, ":"); ok {
		return tag
	}
	return "latest"
}

// changedEnv names the variables the compose file would set differently from
// the running container. Only names are returned: the values are secrets.
func changedEnv(want map[string]*string, have []string) []string {
	running := map[string]string{}
	for _, entry := range have {
		k, v, _ := strings.Cut(entry, "=")
		running[k] = v
	}
	var changed []string
	for k, v := range want {
		if v == nil {
			continue
		}
		// `compose config` doubles every dollar sign.
		if got, ok := running[k]; !ok || got != strings.ReplaceAll(*v, "$$", "$") {
			changed = append(changed, k)
		}
	}
	slices.Sort(changed)
	return changed
}

// parseVersion reads "1.41" or "v1.41".
func parseVersion(s string) (major, minor int, ok bool) {
	a, b, ok := strings.Cut(strings.TrimPrefix(s, "v"), ".")
	if !ok {
		return 0, 0, false
	}
	major, err1 := strconv.Atoi(a)
	minor, err2 := strconv.Atoi(b)
	return major, minor, err1 == nil && err2 == nil && major >= 0 && minor >= 0
}

// Newer reports whether version a is a later release than b.
func Newer(a, b string) bool {
	am, an, ok1 := parseVersion(a)
	bm, bn, ok2 := parseVersion(b)
	return ok1 && ok2 && (am > bm || am == bm && an > bn)
}

// restoreTags points the compose file's image names back at the old images.
func (u *Updater) restoreTags(ctx context.Context, j *job) error {
	var errs []error
	for _, t := range []target{j.Core, j.Workspace} {
		_, err := u.docker(ctx, commandTimeout, "image", "tag", t.OldID, t.Ref)
		errs = append(errs, err)
	}
	return errors.Join(errs...)
}

// pull fetches the newest images and checks they can replace what is running.
// It returns "" when there is nothing newer.
func (u *Updater) pull(ctx context.Context, j *job) (string, error) {
	old, err := u.image(ctx, j.Core.OldID)
	if err != nil {
		return "", err
	}
	from := old.Config.Labels[versionLabel]
	if _, _, ok := parseVersion(from); !ok {
		return "", refuse("this Jammy was built from source, so update it by hand")
	}
	u.update(func(s *state) { s.Status.From = from })

	if _, err := u.compose(ctx, pullTimeout, j, "pull", coreService, workspaceService); err != nil {
		return "", err
	}
	core, err := u.image(ctx, j.Core.Ref)
	if err != nil {
		return "", err
	}
	to := core.Config.Labels[versionLabel]
	if !Newer(to, from) {
		return "", nil
	}
	workspace, err := u.image(ctx, j.Workspace.Ref)
	if err != nil {
		return "", err
	}
	if workspace.Config.Labels[versionLabel] != to {
		return "", refuse("release %s is still being published. Try again in a few minutes", to)
	}
	if core.Config.Labels[stackLabel] != old.Config.Labels[stackLabel] {
		return "", refuse("release %s also changes docker-compose.yml, so update this one on the server: git pull, then docker compose pull and docker compose up -d", to)
	}
	return to, nil
}

func (u *Updater) health(ctx context.Context, j *job) int {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	res, err := u.Docker(ctx, u.composeArgs(j.Project, "exec", "-T", coreService, "/usr/local/bin/jammy-core", "healthcheck")...)
	if err != nil {
		return ipc.HealthDown
	}
	return res.Code
}

// exited reports that a container has stopped since it was created, including
// one that Docker's restart policy has since started again.
func (u *Updater) exited(ctx context.Context, name string) bool {
	c, err := u.container(ctx, name)
	return err == nil && (c.State.Status == "exited" || c.State.Status == "restarting" || c.RestartCount > 0)
}

// waitHealthy wants two good answers in a row, so that a core which starts and
// then exits does not pass.
func (u *Updater) waitHealthy(ctx context.Context, j *job) error {
	ctx, cancel := context.WithTimeout(ctx, u.HealthTimeout)
	defer cancel()
	good := 0
	for {
		code := u.health(ctx, j)
		if code == ipc.HealthOK || code == ipc.HealthDegraded && j.Health != ipc.HealthOK {
			good++
		} else {
			good = 0
		}
		if good == 2 {
			return nil
		}
		// A new release that exits has failed, so do not wait for it.
		if code == ipc.HealthDown && u.exited(ctx, coreService) {
			return errors.New("Jammy did not start")
		}
		select {
		case <-ctx.Done():
			if code == ipc.HealthDegraded {
				return errors.New("Jammy started but could not reach its workspace")
			}
			return errors.New("Jammy did not start")
		case <-time.After(u.HealthInterval):
		}
	}
}

func (u *Updater) run(ctx context.Context) {
	j, err := u.prepare(ctx)
	if err != nil {
		u.finish(resultOf(err), err.Error())
		return
	}
	u.update(func(s *state) { s.Job = j })
	u.phase(ipc.UpdatePulling)

	to, err := u.pull(ctx, j)
	if err != nil || to == "" {
		if tagErr := u.restoreTags(ctx, j); tagErr != nil {
			log.Printf("update: %v", tagErr)
		}
		if err != nil {
			u.finish(resultOf(err), err.Error())
		} else {
			u.finish(ipc.UpdateUpToDate, "Jammy is up to date")
		}
		return
	}
	u.update(func(s *state) { s.Status.To = to })
	j.Health = u.health(ctx, j)

	u.phase(ipc.UpdateBackingUp)
	for _, t := range []target{j.Core, j.Workspace} {
		if _, err := u.docker(ctx, commandTimeout, "image", "tag", t.OldID, repoOf(t.Ref)+":"+previousTag); err != nil {
			u.abandon(ctx, j, err)
			return
		}
	}
	if _, err := u.compose(ctx, commandTimeout, j, "stop", coreService); err != nil {
		u.abandon(ctx, j, err)
		return
	}
	if err := backup(u.DataDir, u.backupPath()); err != nil {
		u.abandon(ctx, j, fmt.Errorf("could not back up the data: %w", err))
		return
	}
	// Saved before the new core can touch the data.
	u.update(func(s *state) { j.BackupReady = true; s.Status.Phase = ipc.UpdateRestarting })

	if err := u.up(ctx, j); err != nil {
		u.rollback(ctx, j, err)
		return
	}
	u.phase(ipc.UpdateChecking)
	if err := u.waitHealthy(ctx, j); err != nil {
		u.rollback(ctx, j, err)
		return
	}
	u.prune(ctx, j)
	u.finish(ipc.UpdateUpdated, "Updated to "+to)
}

func resultOf(err error) ipc.UpdateResult {
	if errors.As(err, &refusal{}) {
		return ipc.UpdateRefused
	}
	return ipc.UpdateFailed
}

func repoOf(ref string) string {
	slash := strings.LastIndex(ref, "/")
	if colon := strings.LastIndex(ref, ":"); colon > slash {
		return ref[:colon]
	}
	return ref
}

// abandon gives up while the old containers are still there and the data is
// untouched.
func (u *Updater) abandon(ctx context.Context, j *job, cause error) {
	err := errors.Join(u.restoreTags(ctx, j), u.up(ctx, j))
	if err != nil {
		u.finish(ipc.UpdateFailed, fmt.Sprintf("%v. Restarting the old version also failed: %v", cause, err))
		return
	}
	u.finish(ipc.UpdateFailed, cause.Error()+". Nothing was changed")
}

// rollback puts the old images and the data from before the update back.
func (u *Updater) rollback(ctx context.Context, j *job, cause error) {
	u.phase(ipc.UpdateRollingBack)
	err := func() error {
		_, stopErr := u.compose(ctx, commandTimeout, j, "stop", coreService, workspaceService)
		if j.BackupReady {
			// Restoring under a running core would corrupt the data.
			err := stopErr
			if err == nil {
				err = restore(u.backupPath(), u.DataDir)
			}
			if err != nil {
				u.update(func(s *state) { s.KeepBackup = true })
				return fmt.Errorf("could not restore the data: %w", err)
			}
			// The old core writes to the data from here on, so a second
			// rollback must not overwrite it again.
			u.update(func(*state) { j.BackupReady = false })
		}
		if err := u.restoreTags(ctx, j); err != nil {
			return err
		}
		if err := u.up(ctx, j, "--force-recreate"); err != nil {
			return err
		}
		return u.waitHealthy(ctx, j)
	}()
	if err != nil {
		u.finish(ipc.UpdateFailed, fmt.Sprintf("the update failed (%v) and so did going back: %v. The data from before is in the jammy_backup volume", cause, err))
		return
	}
	u.finish(ipc.UpdateRolledBack, fmt.Sprintf("%v, so the old version and its data were put back", cause))
}

// prune removes the images the update before this one replaced.
func (u *Updater) prune(ctx context.Context, j *job) {
	u.mu.Lock()
	older := u.state.Previous
	u.mu.Unlock()
	for _, id := range older {
		if id != j.Core.OldID && id != j.Workspace.OldID {
			// Fails harmlessly if something else still uses the image.
			if _, err := u.docker(ctx, commandTimeout, "image", "rm", id); err != nil {
				log.Printf("prune: %v", err)
			}
		}
	}
	u.update(func(s *state) { s.Previous = []string{j.Core.OldID, j.Workspace.OldID} })
}

// Recover finishes off an update that the updater did not live to complete,
// for example because the server rebooted part way through.
func (u *Updater) Recover(ctx context.Context) {
	u.mu.Lock()
	phase, j := u.state.Status.Phase, u.state.Job
	u.mu.Unlock()
	if phase == ipc.UpdateIdle {
		return
	}
	cause := errors.New("the update was interrupted")
	switch {
	case j == nil:
		u.finish(ipc.UpdateFailed, cause.Error()+". Nothing was changed")
	case phase == ipc.UpdatePulling || phase == ipc.UpdateBackingUp:
		u.abandon(ctx, j, cause)
	default:
		u.rollback(ctx, j, cause)
	}
}
