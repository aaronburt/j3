package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/aaronburt/j3/internal/ipc"
	"github.com/aaronburt/j3/internal/updater"
)

// Updater is core's side of the optional jammy-updater container. Core can ask
// it two things: how it is going, and to update.
type Updater struct {
	client *http.Client
}

var errUpdateRunning = errors.New("an update is already running")

// NewUpdater talks to the updater's unix socket. Nothing has to be listening.
func NewUpdater(socket string) *Updater {
	return &Updater{client: &http.Client{
		Timeout: 10 * time.Second,
		Transport: &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, "unix", socket)
		}},
	}}
}

func (u *Updater) do(ctx context.Context, method, path string) (ipc.UpdateStatus, error) {
	var status ipc.UpdateStatus
	req, err := http.NewRequestWithContext(ctx, method, "http://updater"+path, nil)
	if err != nil {
		return status, err
	}
	res, err := u.client.Do(req)
	if err != nil {
		return status, err
	}
	defer res.Body.Close()
	switch res.StatusCode {
	case http.StatusOK, http.StatusAccepted:
	case http.StatusConflict:
		return status, errUpdateRunning
	default:
		return status, fmt.Errorf("updater answered %d", res.StatusCode)
	}
	err = json.NewDecoder(io.LimitReader(res.Body, 64<<10)).Decode(&status)
	return status, err
}

const releaseURL = "https://api.github.com/repos/aaronburt/j3/releases/latest"

var releaseTag = regexp.MustCompile(`^v\d{1,6}\.\d{1,6}$`)

// releaseCache remembers the newest published release, so that opening the page
// does not ask GitHub every time.
type releaseCache struct {
	mu      sync.Mutex
	url     string // overrides releaseURL in tests
	latest  string
	failed  bool
	checked time.Time
}

// get returns the newest release, such as "1.41", or "" if GitHub could not
// say. force asks again, but no more than once a minute.
func (c *releaseCache) get(ctx context.Context, force bool) string {
	c.mu.Lock()
	defer c.mu.Unlock()
	keep := time.Hour
	if c.failed {
		keep = 5 * time.Minute
	}
	if force {
		keep = time.Minute
	}
	if !c.checked.IsZero() && time.Since(c.checked) < keep {
		return c.latest
	}
	latest, err := c.fetch(ctx)
	c.checked, c.failed = time.Now(), err != nil
	if err == nil {
		c.latest = latest
	}
	return c.latest
}

func (c *releaseCache) fetch(ctx context.Context) (string, error) {
	url := c.url
	if url == "" {
		url = releaseURL
	}
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "jammy")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return "", err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return "", fmt.Errorf("GitHub answered %d", res.StatusCode)
	}
	var release struct {
		TagName string `json:"tag_name"`
	}
	if err := json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(&release); err != nil {
		return "", err
	}
	if !releaseTag.MatchString(release.TagName) {
		return "", fmt.Errorf("unexpected release tag")
	}
	return strings.TrimPrefix(release.TagName, "v"), nil
}

type updateJSON struct {
	Current string `json:"current"`
	// Enabled is whether the updater container answers. The rest is only
	// filled in when it does.
	Enabled bool              `json:"enabled"`
	Latest  string            `json:"latest,omitempty"`
	Newer   bool              `json:"newer,omitempty"`
	Busy    int               `json:"busy,omitempty"` // chats being answered now
	Status  *ipc.UpdateStatus `json:"status,omitempty"`
}

// getUpdate reports the version and, with the updater on, whether there is a
// newer one and how the last update went. ?refresh=1 checks GitHub again.
func (s *Server) getUpdate(w http.ResponseWriter, r *http.Request) {
	out := updateJSON{Current: s.Version}
	if s.Updater != nil {
		if status, err := s.Updater.do(r.Context(), http.MethodGet, "/status"); err == nil {
			out.Enabled, out.Status = true, &status
			out.Latest = s.releases.get(r.Context(), r.URL.Query().Get("refresh") != "")
			out.Newer = updater.Newer(out.Latest, s.Version)
			out.Busy = s.live.count()
		}
	}
	writeJSON(w, http.StatusOK, out)
}

// postUpdate starts an update. It restarts core, which cuts off any reply being
// written, so that needs {"force": true}.
func (s *Server) postUpdate(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Force bool `json:"force"`
	}
	// A JSON content type keeps another site's form from starting an update.
	if ct := r.Header.Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
		writeJSON(w, http.StatusUnsupportedMediaType, map[string]string{"error": "send application/json"})
		return
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<10)).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON"})
		return
	}
	if s.Updater == nil {
		writeJSON(w, http.StatusConflict, map[string]string{"error": "the updater is not turned on"})
		return
	}
	if busy := s.live.count(); busy > 0 && !body.Force {
		writeJSON(w, http.StatusConflict, map[string]any{"error": "Jammy is replying to a chat, which updating would cut off", "busy": busy})
		return
	}
	status, err := s.Updater.do(r.Context(), http.MethodPost, "/update")
	switch {
	case errors.Is(err, errUpdateRunning):
		writeJSON(w, http.StatusConflict, map[string]string{"error": err.Error()})
	case err != nil:
		writeJSON(w, http.StatusConflict, map[string]string{"error": "the updater is not turned on"})
	default:
		writeJSON(w, http.StatusAccepted, status)
	}
}
