package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync/atomic"
)

type Env struct {
	MasterKey   []byte
	AccessToken string
	DataDir     string
	SearxngURL  string
	BrowserCDP  string
}

func LoadEnv() (Env, error) {
	key, err := ParseMasterKey(os.Getenv("JAMMY_MASTER_KEY"))
	if err != nil {
		return Env{}, err
	}
	token := os.Getenv("JAMMY_ACCESS_TOKEN")
	if token == "" {
		return Env{}, errors.New("JAMMY_ACCESS_TOKEN is required")
	}
	dir := os.Getenv("JAMMY_DATA_DIR")
	if dir == "" {
		dir = "/data"
	}
	return Env{
		MasterKey:   key,
		AccessToken: token,
		DataDir:     dir,
		SearxngURL:  os.Getenv("JAMMY_SEARXNG_URL"),
		BrowserCDP:  os.Getenv("JAMMY_BROWSER_CDP"),
	}, nil
}

type Provider struct {
	Name    string   `json:"name"`
	APIKey  string   `json:"api_key"`
	BaseURL string   `json:"base_url,omitempty"`
	Models  []string `json:"models,omitempty"`
}

type Price struct {
	InUSDPerMTok  float64 `json:"in_usd_per_mtok"`
	OutUSDPerMTok float64 `json:"out_usd_per_mtok"`
}

type MCPServer struct {
	Name    string            `json:"name"`
	URL     string            `json:"url"`
	Headers map[string]string `json:"headers,omitempty"`
}

// SSHHost is a trusted SSH endpoint. PrivateKey is stored only inside the
// encrypted runtime config and is never sent to the model, the workspace or
// the UI. Approval is "" (follow the ssh_exec tool policy, "smart" by default,
// so the classifier checks each command against the user's request), "ask"
// (always prompt) or "auto" (never prompt).
type SSHHost struct {
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	Host        string `json:"host"`
	Port        int    `json:"port,omitempty"`
	User        string `json:"user"`
	PrivateKey  string `json:"private_key"`
	HostKey     string `json:"host_key"`
	Approval    string `json:"approval,omitempty"`
}

func (h SSHHost) Auto() bool { return h.Approval == "auto" }

func (rc *RuntimeConfig) SSHHost(name string) (SSHHost, bool) {
	if rc == nil {
		return SSHHost{}, false
	}
	for _, h := range rc.SSHHosts {
		if h.Name == name {
			return h, true
		}
	}
	return SSHHost{}, false
}

type MediaConfig struct {
	Vision        string `json:"vision,omitempty"`
	OCR           string `json:"ocr,omitempty"`
	AudioIn       string `json:"audio_in,omitempty"`
	AudioInMode   string `json:"audio_in_mode,omitempty"`
	AudioOut      string `json:"audio_out,omitempty"`
	AudioOutVoice string `json:"audio_out_voice,omitempty"`
}

func NormalizeModelID(provider, model string) string {
	model = strings.TrimSpace(model)
	provider = strings.TrimSpace(provider)
	if model == "" || provider == "" {
		return model
	}
	prefix := provider + "/"
	for len(model) >= len(prefix) && strings.EqualFold(model[:len(prefix)], prefix) {
		model = strings.TrimSpace(model[len(prefix):])
	}
	return model
}

func ParseModelRef(raw string) (provider, model string, ok bool) {
	provider, model, ok = strings.Cut(strings.TrimSpace(raw), "/")
	if !ok || provider == "" || model == "" {
		return "", "", false
	}
	model = NormalizeModelID(provider, model)
	if model == "" {
		return "", "", false
	}
	return provider, model, true
}

func NormalizeModelRef(raw string) string {
	provider, model, ok := ParseModelRef(raw)
	if !ok {
		return strings.TrimSpace(raw)
	}
	return provider + "/" + model
}

func (m MediaConfig) EffectiveAudioInMode() string {
	if strings.TrimSpace(m.AudioInMode) == "chat_audio" {
		return "chat_audio"
	}
	return "transcription"
}

type RuntimeConfig struct {
	Providers           map[string]Provider `json:"providers"`
	DefaultProvider     string              `json:"default_provider"`
	DefaultModel        string              `json:"default_model"`
	Fallbacks           []string            `json:"fallbacks,omitempty"`
	MaxSteps            int                 `json:"max_steps"`
	CustomIntroductions bool                `json:"custom_introductions,omitempty"`
	ReasoningEffort     string              `json:"reasoning_effort,omitempty"`
	CompactLimit        int                 `json:"compact_limit,omitempty"`
	Media               MediaConfig         `json:"media,omitempty"`
	ClassifierModel     string              `json:"classifier_model,omitempty"`
	Approvals           map[string]string   `json:"approvals,omitempty"`
	Prices              map[string]Price    `json:"prices,omitempty"`
	MCPServers          []MCPServer         `json:"mcp_servers,omitempty"`
	SSHHosts            []SSHHost           `json:"ssh_hosts,omitempty"`
}

var DefaultApprovals = map[string]string{
	"shell_exec":         "auto",
	"file_read":          "auto",
	"file_write":         "auto",
	"file_patch":         "auto",
	"file_search":        "auto",
	"memory_read":        "auto",
	"skill_load":         "auto",
	"session_search":     "auto",
	"subagent_run":       "auto",
	"web_search":         "auto",
	"web_fetch":          "ask",
	"web_screenshot":     "ask",
	"attach_file":        "auto",
	"vision_analyze":     "auto",
	"ocr_extract":        "auto",
	"audio_transcribe":   "auto",
	"audio_speak":        "auto",
	"mcp_list_resources": "auto",
	"mcp_read_resource":  "auto",
	"ssh_hosts":          "auto",
	"ssh_exec":           "smart",
	"memory_append":      "ask",
	"memory_replace":     "ask",
	"skill_save":         "ask",
}

func (rc *RuntimeConfig) Policy(tool string) string {
	if v, ok := rc.ExplicitPolicy(tool); ok {
		return v
	}
	if v, ok := DefaultApprovals[tool]; ok {
		switch v {
		case "auto", "smart", "ask", "deny":
			return v
		}
	}
	return "ask"
}

func (rc *RuntimeConfig) ExplicitPolicy(tool string) (string, bool) {
	if rc == nil {
		return "", false
	}
	v, ok := rc.Approvals[tool]
	if !ok {
		return "", false
	}
	switch v {
	case "auto", "smart", "ask", "deny":
		return v, true
	default:
		return "ask", true
	}
}

var envProviders = []struct{ name, env string }{
	{"openai", "OPENAI_API_KEY"},
	{"anthropic", "ANTHROPIC_API_KEY"},
	{"gemini", "GEMINI_API_KEY"},
	{"opencode-go", "OPENCODE_API_KEY"},
}

func SeedRuntime() (*RuntimeConfig, error) {
	rc := &RuntimeConfig{Providers: map[string]Provider{}, MaxSteps: 25}
	for _, p := range envProviders {
		if key := os.Getenv(p.env); key != "" {
			rc.Providers[p.name] = Provider{Name: p.name, APIKey: key}
			if rc.DefaultProvider == "" {
				rc.DefaultProvider = p.name
			}
		}
	}
	if raw := os.Getenv("JAMMY_MODEL_PRICES"); raw != "" {
		var parsed map[string]Price
		if err := json.Unmarshal([]byte(raw), &parsed); err != nil {
			return nil, fmt.Errorf("JAMMY_MODEL_PRICES: %w", err)
		}
		rc.Prices = parsed
		for model, p := range rc.Prices {
			if p.InUSDPerMTok < 0 || p.OutUSDPerMTok < 0 {
				return nil, fmt.Errorf("JAMMY_MODEL_PRICES: %q has negative price", model)
			}
		}
	}
	rc.DefaultModel = NormalizeModelID(rc.DefaultProvider, os.Getenv("JAMMY_DEFAULT_MODEL"))
	return rc, nil
}

func ApplyEnvPrices(rc *RuntimeConfig) error {
	raw := os.Getenv("JAMMY_MODEL_PRICES")
	if raw == "" || rc == nil {
		return nil
	}
	var parsed map[string]Price
	if err := json.Unmarshal([]byte(raw), &parsed); err != nil {
		return fmt.Errorf("JAMMY_MODEL_PRICES: %w", err)
	}
	for model, p := range parsed {
		if p.InUSDPerMTok < 0 || p.OutUSDPerMTok < 0 {
			return fmt.Errorf("JAMMY_MODEL_PRICES: %q has negative price", model)
		}
	}
	if rc.Prices == nil {
		rc.Prices = make(map[string]Price, len(parsed))
	}
	for model, p := range parsed {
		rc.Prices[model] = p
	}
	return nil
}

type Holder struct {
	p atomic.Pointer[RuntimeConfig]
}

func NewHolder(rc *RuntimeConfig) *Holder {
	h := &Holder{}
	h.p.Store(rc)
	return h
}

func (h *Holder) Load() *RuntimeConfig { return h.p.Load() }

func (h *Holder) Store(rc *RuntimeConfig) { h.p.Store(rc) }
