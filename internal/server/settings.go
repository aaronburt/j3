package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/aaronburt/j3/internal/config"
)

type providerJSON struct {
	Name       string   `json:"name"`
	Configured bool     `json:"configured"`
	KeyHint    string   `json:"key_hint"`
	BaseURL    string   `json:"base_url"`
	Models     []string `json:"models"`
}

type settingsJSON struct {
	DefaultProvider     string             `json:"default_provider"`
	DefaultModel        string             `json:"default_model"`
	Fallbacks           []string           `json:"fallbacks"`
	GoalSteps           int                `json:"goal_steps"`
	GoalExtendSteps     int                `json:"goal_extend_steps"`
	GoalMaxExtensions   int                `json:"goal_max_extensions"`
	HeartbeatMinutes    int                `json:"heartbeat_minutes"`
	CustomIntroductions bool               `json:"custom_introductions"`
	ReasoningEffort     string             `json:"reasoning_effort"`
	GoalReasoning       string             `json:"goal_reasoning"`
	CompactLimit        int                `json:"compact_limit"`
	Media               config.MediaConfig `json:"media"`
	ClassifierModel     string             `json:"classifier_model"`
	ClassifierReasoning string             `json:"classifier_reasoning"`
	Approvals           map[string]string  `json:"approvals"`
	Providers           []providerJSON     `json:"providers"`
}

type settingsUpdate struct {
	DefaultProvider     *string             `json:"default_provider"`
	DefaultModel        *string             `json:"default_model"`
	Fallbacks           *[]string           `json:"fallbacks"`
	GoalSteps           *int                `json:"goal_steps"`
	GoalExtendSteps     *int                `json:"goal_extend_steps"`
	GoalMaxExtensions   *int                `json:"goal_max_extensions"`
	HeartbeatMinutes    *int                `json:"heartbeat_minutes"`
	CustomIntroductions *bool               `json:"custom_introductions"`
	ReasoningEffort     *string             `json:"reasoning_effort"`
	GoalReasoning       *string             `json:"goal_reasoning"`
	CompactLimit        *int                `json:"compact_limit"`
	Media               *config.MediaConfig `json:"media"`
	ClassifierModel     *string             `json:"classifier_model"`
	ClassifierReasoning *string             `json:"classifier_reasoning"`
	Approvals           *map[string]string  `json:"approvals"`
}

type providerUpdate struct {
	APIKey  *string   `json:"api_key"`
	BaseURL *string   `json:"base_url"`
	Models  *[]string `json:"models"`
}

func keyHint(key string) string {
	if key == "" {
		return ""
	}
	r := []rune(key)
	if len(r) <= 12 {
		return "••••"
	}
	return "••••" + string(r[len(r)-4:])
}

func validProviderName(name string) bool {
	if name == "" || utf8.RuneCountInString(name) > 64 {
		return false
	}
	for _, r := range name {
		if r == '/' || unicode.IsSpace(r) || unicode.IsControl(r) {
			return false
		}
	}
	return true
}

func validReasoningEffort(raw string) (string, bool) {
	switch v := strings.TrimSpace(raw); v {
	case "", "auto":
		return "auto", true
	case "low", "medium", "high":
		return v, true
	default:
		return "", false
	}
}

func validClassifierReasoning(raw string) (string, bool) {
	switch v := strings.TrimSpace(raw); v {
	case "", "auto":
		return "auto", true
	case "off", "low", "medium", "high":
		return v, true
	default:
		return "", false
	}
}

func validAudioInMode(raw string) (string, bool) {
	switch v := strings.TrimSpace(raw); v {
	case "", "transcription":
		return "transcription", true
	case "chat_audio":
		return "chat_audio", true
	default:
		return "", false
	}
}

func validateMediaModel(rc *config.RuntimeConfig, field, raw string) (string, error) {
	v := strings.TrimSpace(raw)
	if v == "" {
		return "", nil
	}
	provider, model, ok := config.ParseModelRef(v)
	if !ok {
		return "", fmt.Errorf("invalid media.%s %q: expected provider/model", field, v)
	}
	if _, exists := rc.Providers[provider]; !exists {
		return "", fmt.Errorf("unknown media.%s provider %q", field, provider)
	}
	return provider + "/" + model, nil
}

func settingsFrom(rc *config.RuntimeConfig) settingsJSON {
	fallbacks := append([]string{}, rc.Fallbacks...)
	approvals := make(map[string]string, len(rc.Approvals))
	reasoningEffort := "auto"
	if v, ok := validReasoningEffort(rc.ReasoningEffort); ok {
		reasoningEffort = v
	}
	classifierReasoning := "auto"
	if v, ok := validClassifierReasoning(rc.ClassifierReasoning); ok {
		classifierReasoning = v
	}
	media := rc.Media
	media.AudioInMode = media.EffectiveAudioInMode()
	for k, v := range rc.Approvals {
		approvals[k] = v
	}
	names := make([]string, 0, len(rc.Providers))
	for name := range rc.Providers {
		names = append(names, name)
	}
	sort.Strings(names)
	providers := make([]providerJSON, 0, len(names))
	for _, name := range names {
		p := rc.Providers[name]
		providers = append(providers, providerJSON{
			Name:       name,
			Configured: p.APIKey != "",
			KeyHint:    keyHint(p.APIKey),
			BaseURL:    p.BaseURL,
			Models:     append([]string{}, p.Models...),
		})
	}
	goalSteps, goalExtend, goalMaxExt := rc.GoalLimits()
	return settingsJSON{
		DefaultProvider:     rc.DefaultProvider,
		DefaultModel:        rc.DefaultModel,
		Fallbacks:           fallbacks,
		GoalSteps:           goalSteps,
		GoalExtendSteps:     goalExtend,
		GoalMaxExtensions:   goalMaxExt,
		HeartbeatMinutes:    rc.Heartbeat(),
		CustomIntroductions: rc.CustomIntroductions,
		ReasoningEffort:     reasoningEffort,
		GoalReasoning:       rc.GoalReasoningEffort(),
		CompactLimit:        rc.CompactLimit,
		Media:               media,
		ClassifierModel:     rc.ClassifierModel,
		ClassifierReasoning: classifierReasoning,
		Approvals:           approvals,
		Providers:           providers,
	}
}

func cloneRuntime(rc *config.RuntimeConfig) *config.RuntimeConfig {
	out := &config.RuntimeConfig{
		Providers:           make(map[string]config.Provider, len(rc.Providers)),
		DefaultProvider:     rc.DefaultProvider,
		DefaultModel:        rc.DefaultModel,
		Fallbacks:           append([]string(nil), rc.Fallbacks...),
		GoalSteps:           rc.GoalSteps,
		GoalExtendSteps:     rc.GoalExtendSteps,
		GoalMaxExtensions:   rc.GoalMaxExtensions,
		HeartbeatMinutes:    rc.HeartbeatMinutes,
		CustomIntroductions: rc.CustomIntroductions,
		ReasoningEffort:     rc.ReasoningEffort,
		GoalReasoning:       rc.GoalReasoning,
		CompactLimit:        rc.CompactLimit,
		Media:               rc.Media,
		ClassifierModel:     rc.ClassifierModel,
		ClassifierReasoning: rc.ClassifierReasoning,
		Approvals:           make(map[string]string, len(rc.Approvals)),
		Prices:              make(map[string]config.Price, len(rc.Prices)),
		MCPServers:          cloneMCPServers(rc.MCPServers),
		Notify:              rc.Notify,
	}
	for name, p := range rc.Providers {
		cp := p
		cp.Models = append([]string(nil), p.Models...)
		out.Providers[name] = cp
	}
	for k, v := range rc.Approvals {
		out.Approvals[k] = v
	}
	for k, v := range rc.Prices {
		out.Prices[k] = v
	}
	if rc.Secrets != nil {
		out.Secrets = make(map[string]config.Secret, len(rc.Secrets))
		for k, v := range rc.Secrets {
			out.Secrets[k] = config.Secret{Value: v.Value, Hosts: append([]string(nil), v.Hosts...)}
		}
	}
	if rc.SSHApprovals != nil {
		out.SSHApprovals = make(map[string]string, len(rc.SSHApprovals))
		for k, v := range rc.SSHApprovals {
			out.SSHApprovals[k] = v
		}
	}
	return out
}

func applySettings(rc *config.RuntimeConfig, req *settingsUpdate) error {
	if req.DefaultProvider != nil {
		if _, ok := rc.Providers[*req.DefaultProvider]; !ok {
			return fmt.Errorf("unknown default provider %q", *req.DefaultProvider)
		}
		rc.DefaultProvider = *req.DefaultProvider
	}
	if req.DefaultModel != nil {
		rc.DefaultModel = config.NormalizeModelID(rc.DefaultProvider, *req.DefaultModel)
	}
	if req.Fallbacks != nil {
		out := make([]string, 0, len(*req.Fallbacks))
		for _, f := range *req.Fallbacks {
			provider, model, ok := config.ParseModelRef(f)
			if !ok {
				return fmt.Errorf("invalid fallback %q", f)
			}
			if _, exists := rc.Providers[provider]; !exists {
				return fmt.Errorf("unknown fallback provider %q", provider)
			}
			out = append(out, provider+"/"+model)
		}
		rc.Fallbacks = out
	}
	for _, g := range []struct {
		name string
		in   *int
		out  *int
		max  int
	}{
		{"goal_steps", req.GoalSteps, &rc.GoalSteps, 1000},
		{"goal_extend_steps", req.GoalExtendSteps, &rc.GoalExtendSteps, 200},
		{"goal_max_extensions", req.GoalMaxExtensions, &rc.GoalMaxExtensions, 100},
	} {
		if g.in == nil {
			continue
		}
		if *g.in < 1 || *g.in > g.max {
			return fmt.Errorf("%s must be between 1 and %d", g.name, g.max)
		}
		*g.out = *g.in
	}
	if req.HeartbeatMinutes != nil {
		v := *req.HeartbeatMinutes
		if v < 0 || v > 1440 {
			return errors.New("heartbeat_minutes must be 0 (off) or between 1 and 1440")
		}
		rc.HeartbeatMinutes = &v
	}
	if req.CustomIntroductions != nil {
		rc.CustomIntroductions = *req.CustomIntroductions
	}
	if req.GoalReasoning != nil {
		v := strings.TrimSpace(*req.GoalReasoning)
		if _, ok := validReasoningEffort(v); !ok && v != config.GoalReasoningHighest {
			return fmt.Errorf("invalid goal reasoning %q", v)
		}
		rc.GoalReasoning = v
	}
	if req.ReasoningEffort != nil {
		v, ok := validReasoningEffort(*req.ReasoningEffort)
		if !ok {
			return fmt.Errorf("invalid reasoning effort %q", strings.TrimSpace(*req.ReasoningEffort))
		}
		rc.ReasoningEffort = v
	}
	if req.CompactLimit != nil {
		v := *req.CompactLimit
		if v != 0 && (v < 1024 || v > 10000000) {
			return errors.New("compact_limit must be 0 or between 1024 and 10000000")
		}
		rc.CompactLimit = v
	}
	if req.Media != nil {
		vision, err := validateMediaModel(rc, "vision", req.Media.Vision)
		if err != nil {
			return err
		}
		ocr, err := validateMediaModel(rc, "ocr", req.Media.OCR)
		if err != nil {
			return err
		}
		audioIn, err := validateMediaModel(rc, "audio_in", req.Media.AudioIn)
		if err != nil {
			return err
		}
		audioInMode, ok := validAudioInMode(req.Media.AudioInMode)
		if !ok {
			return fmt.Errorf("invalid media.audio_in_mode %q", strings.TrimSpace(req.Media.AudioInMode))
		}
		audioOut, err := validateMediaModel(rc, "audio_out", req.Media.AudioOut)
		if err != nil {
			return err
		}
		voice := strings.TrimSpace(req.Media.AudioOutVoice)
		if utf8.RuneCountInString(voice) > 64 {
			return errors.New("media.audio_out_voice must be at most 64 characters")
		}
		rc.Media = config.MediaConfig{
			Vision:        vision,
			OCR:           ocr,
			AudioIn:       audioIn,
			AudioInMode:   audioInMode,
			AudioOut:      audioOut,
			AudioOutVoice: voice,
		}
	}
	if req.ClassifierReasoning != nil {
		v, ok := validClassifierReasoning(*req.ClassifierReasoning)
		if !ok {
			return fmt.Errorf("invalid classifier reasoning %q", strings.TrimSpace(*req.ClassifierReasoning))
		}
		rc.ClassifierReasoning = v
	}
	if req.ClassifierModel != nil {
		v, err := validateMediaModel(rc, "classifier_model", *req.ClassifierModel)
		if err != nil {
			return errors.New(strings.Replace(err.Error(), "media.classifier_model", "classifier_model", 1))
		}
		rc.ClassifierModel = v
	}
	if req.Approvals != nil {
		out := make(map[string]string, len(*req.Approvals))
		for tool, mode := range *req.Approvals {
			if tool == "" || utf8.RuneCountInString(tool) > 64 {
				return errors.New("approval tool name must be 1 to 64 characters")
			}
			switch mode {
			case "auto", "smart", "ask", "deny":
			default:
				return fmt.Errorf("invalid approval mode %q", mode)
			}
			out[tool] = mode
		}
		rc.Approvals = out
	}
	return nil
}

func validateBaseURL(raw string) error {
	if raw == "" {
		return nil
	}
	u, err := url.Parse(raw)
	if err != nil {
		return fmt.Errorf("invalid base_url: %w", err)
	}
	if (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return errors.New("base_url must be an http(s) URL")
	}
	return nil
}

func (s *Server) getSettings(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, settingsFrom(s.Config.Load()))
}

func (s *Server) putSettings(w http.ResponseWriter, r *http.Request) {
	var req settingsUpdate
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	s.settingsMu.Lock()
	defer s.settingsMu.Unlock()
	old := s.Config.Load()
	next := cloneRuntime(old)
	if err := applySettings(next, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	if err := s.checkMediaImageSupport(r.Context(), old, next); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	s.commitSettings(w, r, old, next)
}

// checkMediaImageSupport rejects a newly chosen vision or OCR model when the
// provider's model listing says it cannot take image input. Models with no
// modality metadata, and listing failures, are allowed (best effort).
func (s *Server) checkMediaImageSupport(ctx context.Context, old, next *config.RuntimeConfig) error {
	if s.Agent == nil || s.Agent.LLM == nil {
		return nil
	}
	ml, ok := s.Agent.LLM.(modelLister)
	if !ok {
		return nil
	}
	check := func(field, ref, prev string, accepted ...string) error {
		if ref == "" || ref == prev {
			return nil
		}
		provider, model, ok := config.ParseModelRef(ref)
		if !ok {
			return nil
		}
		models, err := ml.ListProviderModels(ctx, provider, false)
		if err != nil {
			return nil
		}
		for _, m := range models {
			if m.ID != model || len(m.InputModalities) == 0 {
				continue
			}
			for _, have := range m.InputModalities {
				for _, want := range accepted {
					if have == want {
						return nil
					}
				}
			}
			return fmt.Errorf("media.%s: %s does not accept image input (supports: %s); pick a vision-capable model", field, ref, strings.Join(m.InputModalities, ", "))
		}
		return nil
	}
	if err := check("vision", next.Media.Vision, old.Media.Vision, "image"); err != nil {
		return err
	}
	return check("ocr", next.Media.OCR, old.Media.OCR, "image", "pdf")
}

func (s *Server) putProvider(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	if !validProviderName(name) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid provider name"})
		return
	}
	var req providerUpdate
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	s.settingsMu.Lock()
	defer s.settingsMu.Unlock()
	old := s.Config.Load()
	next := cloneRuntime(old)
	prov, ok := next.Providers[name]
	if !ok {
		prov = config.Provider{Name: name}
	}
	prov.Name = name
	if req.APIKey != nil {
		prov.APIKey = *req.APIKey
	}
	if req.BaseURL != nil {
		if err := validateBaseURL(*req.BaseURL); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		prov.BaseURL = *req.BaseURL
	}
	if req.Models != nil {
		prov.Models = append([]string(nil), (*req.Models)...)
	}
	next.Providers[name] = prov
	s.commitSettings(w, r, old, next)
}

func (s *Server) deleteProvider(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	if !validProviderName(name) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid provider name"})
		return
	}
	s.settingsMu.Lock()
	defer s.settingsMu.Unlock()
	old := s.Config.Load()
	next := cloneRuntime(old)
	if _, ok := next.Providers[name]; !ok {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "provider not found"})
		return
	}
	delete(next.Providers, name)
	if next.DefaultProvider == name {
		next.DefaultProvider = ""
		next.DefaultModel = ""
	}
	kept := make([]string, 0, len(next.Fallbacks))
	for _, f := range next.Fallbacks {
		if provider, _, ok := strings.Cut(f, "/"); ok && provider == name {
			continue
		}
		kept = append(kept, f)
	}
	next.Fallbacks = kept
	clearIfProvider := func(ref string) string {
		if provider, _, ok := config.ParseModelRef(ref); ok && provider == name {
			return ""
		}
		return ref
	}
	next.ClassifierModel = clearIfProvider(next.ClassifierModel)
	next.Media.Vision = clearIfProvider(next.Media.Vision)
	next.Media.OCR = clearIfProvider(next.Media.OCR)
	next.Media.AudioIn = clearIfProvider(next.Media.AudioIn)
	next.Media.AudioOut = clearIfProvider(next.Media.AudioOut)
	s.commitSettings(w, r, old, next)
}

func (s *Server) commitSettings(w http.ResponseWriter, r *http.Request, old, next *config.RuntimeConfig) {
	if s.Cipher == nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "settings encryption not configured"})
		return
	}
	if err := config.Save(r.Context(), s.Store, s.Cipher, next); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	s.Config.Store(next)
	if s.SyncProviders != nil {
		if err := s.SyncProviders(next); err != nil {
			s.Config.Store(old)
			syncErr := s.SyncProviders(old)
			saveErr := config.Save(context.WithoutCancel(r.Context()), s.Store, s.Cipher, old)
			if syncErr != nil || saveErr != nil {
				writeJSON(w, http.StatusInternalServerError, map[string]string{"error": errors.Join(err, syncErr, saveErr).Error()})
				return
			}
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
	}
	writeJSON(w, http.StatusOK, settingsFrom(next))
}

const (
	probeTimeout  = 2 * time.Second
	notConfigured = "not configured"
)

var probeClient = &http.Client{
	Timeout: probeTimeout,
	CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	},
}

func probe(ctx context.Context, target string) string {
	ctx, cancel := context.WithTimeout(ctx, probeTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return err.Error()
	}
	resp, err := probeClient.Do(req)
	if err != nil {
		return err.Error()
	}
	defer resp.Body.Close()
	io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<16))
	if resp.StatusCode != http.StatusOK {
		return fmt.Sprintf("status %d", resp.StatusCode)
	}
	return "ok"
}

func (s *Server) searchStatus(ctx context.Context) string {
	if s.SearxngURL == "" {
		return notConfigured
	}
	return probe(ctx, strings.TrimRight(s.SearxngURL, "/")+"/healthz")
}

func browserProbeURL(raw string) (string, bool) {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return "", false
	}
	switch strings.ToLower(u.Scheme) {
	case "ws", "http":
		return "http://" + u.Host + "/json/version", true
	case "wss", "https":
		return "https://" + u.Host + "/json/version", true
	default:
		return "", false
	}
}

func (s *Server) browserStatus(ctx context.Context) string {
	if s.BrowserCDP == "" {
		return notConfigured
	}
	target, ok := browserProbeURL(s.BrowserCDP)
	if !ok {
		return "invalid browser cdp url"
	}
	return probe(ctx, target)
}

func (s *Server) status(w http.ResponseWriter, r *http.Request) {
	resp := map[string]any{"core": "ok"}
	var (
		search  string
		browser string
		wg      sync.WaitGroup
	)
	wg.Add(2)
	go func() {
		defer wg.Done()
		search = s.searchStatus(r.Context())
	}()
	go func() {
		defer wg.Done()
		browser = s.browserStatus(r.Context())
	}()
	if s.WorkspaceHealth == nil {
		resp["workspace_error"] = "workspace health not configured"
	} else {
		h, err := s.WorkspaceHealth(r.Context())
		if err != nil {
			resp["workspace_error"] = err.Error()
		} else {
			resp["workspace"] = h
		}
	}
	wg.Wait()
	resp["search"] = search
	resp["browser"] = browser
	writeJSON(w, http.StatusOK, resp)
}
