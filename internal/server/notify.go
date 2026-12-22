package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"mime"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/aaronburt/j3/internal/config"
)

const notifyTimeout = 10 * time.Second

// The URL is set only by the logged-in user, so a self-hosted server on a
// private address is allowed. Redirects are not followed, to keep the token
// on the host it was entered for.
var notifyClient = &http.Client{
	Timeout: notifyTimeout,
	CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	},
}

// sendNotification publishes to an ntfy topic.
func sendNotification(ctx context.Context, cfg config.NotifyConfig, title, body, fragment string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, cfg.URL, strings.NewReader(body))
	if err != nil {
		return errors.New("invalid notification URL")
	}
	req.Header.Set("Content-Type", "text/plain; charset=utf-8")
	req.Header.Set("Title", mime.QEncoding.Encode("utf-8", title))
	if cfg.PublicURL != "" {
		link := strings.TrimRight(cfg.PublicURL, "/") + "/"
		if fragment != "" {
			link += "#" + fragment
		}
		req.Header.Set("Click", link)
	}
	if cfg.Token != "" {
		req.Header.Set("Authorization", "Bearer "+cfg.Token)
	}
	resp, err := notifyClient.Do(req)
	if err != nil {
		var ue *url.Error
		if errors.As(err, &ue) {
			// The topic in the URL is as good as a password; keep it out of logs.
			err = ue.Err
		}
		return fmt.Errorf("could not reach the notification server: %w", err)
	}
	defer resp.Body.Close()
	io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<16))
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return fmt.Errorf("the notification server answered %d", resp.StatusCode)
	}
	return nil
}

// notify sends in the background; it does nothing when notifications are off.
func (s *Server) notify(title, body, fragment string) {
	cfg := s.Config.Load().Notify
	if cfg.URL == "" {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), notifyTimeout)
		defer cancel()
		if err := sendNotification(ctx, cfg, title, body, fragment); err != nil {
			log.Printf("notify: %v", err)
		}
	}()
}

type notifyJSON struct {
	URL       string `json:"url"`
	HasToken  bool   `json:"has_token"`
	PublicURL string `json:"public_url"`
}

func notifyResponse(c config.NotifyConfig) notifyJSON {
	return notifyJSON{URL: c.URL, HasToken: c.Token != "", PublicURL: c.PublicURL}
}

func (s *Server) getNotifications(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, notifyResponse(s.Config.Load().Notify))
}

func (s *Server) putNotifications(w http.ResponseWriter, r *http.Request) {
	var req struct {
		URL       string  `json:"url"`
		Token     *string `json:"token"`
		PublicURL string  `json:"public_url"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<13)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	req.URL, req.PublicURL = strings.TrimSpace(req.URL), strings.TrimSpace(req.PublicURL)
	for _, raw := range []string{req.URL, req.PublicURL} {
		if err := validateBaseURL(raw); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "addresses must be http(s) URLs"})
			return
		}
	}
	s.settingsMu.Lock()
	defer s.settingsMu.Unlock()
	if s.Cipher == nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "settings encryption not configured"})
		return
	}
	next := cloneRuntime(s.Config.Load())
	// A saved token never follows the URL to a different address.
	if req.URL != next.Notify.URL {
		next.Notify.Token = ""
	}
	if req.Token != nil {
		next.Notify.Token = strings.TrimSpace(*req.Token)
	}
	next.Notify.URL, next.Notify.PublicURL = req.URL, req.PublicURL
	if err := config.Save(r.Context(), s.Store, s.Cipher, next); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	s.Config.Store(next)
	writeJSON(w, http.StatusOK, notifyResponse(next.Notify))
}

func (s *Server) testNotification(w http.ResponseWriter, r *http.Request) {
	cfg := s.Config.Load().Notify
	if cfg.URL == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "set a notification URL first"})
		return
	}
	if err := sendNotification(r.Context(), cfg, "Jammy", "Notifications work.", ""); err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
