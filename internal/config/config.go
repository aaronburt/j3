package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"regexp"
	"strings"
	"sync/atomic"
)

type Env struct {
	MasterKey   []byte
	AccessToken string
	DataDir     string
	SearxngURL  string
	BrowserCDP  string
	// SSHURL and SSHSecret point at the optional jammy-ssh container
	// (gossh-mcp). Both empty means SSH is off.
	SSHURL    string
	SSHSecret string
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
	sshURL, sshSecret := strings.TrimSpace(os.Getenv("JAMMY_SSH_URL")), os.Getenv("JAMMY_SSH_SECRET")
	if (sshURL == "") != (sshSecret == "") {
		return Env{}, errors.New("JAMMY_SSH_URL and JAMMY_SSH_SECRET must be set together")
	}
	return Env{
		SSHURL:      sshURL,
		SSHSecret:   sshSecret,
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

// Secret is a credential the user stored for the model to use without seeing
// it. The model only ever refers to it by name ({{secret:NAME}}); core
// substitutes Value into http_request calls, and only for the listed Hosts.
type Secret struct {
	Value string   `json:"value"`
	Hosts []string `json:"hosts"`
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
	Providers       map[string]Provider `json:"providers"`
	DefaultProvider string              `json:"default_provider"`
	DefaultModel    string              `json:"default_model"`
	Fallbacks       []string            `json:"fallbacks,omitempty"`
	// Goal mode (/goal): GoalSteps is the initial step cap, GoalExtendSteps how
	// many steps the classifier may add each time the cap is hit, and
	// GoalMaxExtensions how many times it may do so. Zero means the default.
	GoalSteps         int `json:"goal_steps,omitempty"`
	GoalExtendSteps   int `json:"goal_extend_steps,omitempty"`
	GoalMaxExtensions int `json:"goal_max_extensions,omitempty"`
	// HeartbeatMinutes is how often core looks for goals that can go on before
	// their next scheduled check-in. Nil means the default and 0 turns it off.
	HeartbeatMinutes    *int   `json:"heartbeat_minutes,omitempty"`
	CustomIntroductions bool   `json:"custom_introductions,omitempty"`
	ReasoningEffort     string `json:"reasoning_effort,omitempty"`
	// GoalReasoning is the reasoning level in saved goals' chats: "" or
	// "highest" for the most the model offers, "auto" to follow
	// ReasoningEffort, or a level.
	GoalReasoning   string      `json:"goal_reasoning,omitempty"`
	CompactLimit    int         `json:"compact_limit,omitempty"`
	Media           MediaConfig `json:"media,omitempty"`
	ClassifierModel string      `json:"classifier_model,omitempty"`
	// ClassifierReasoning is the reasoning level for classifier calls: "" or
	// "auto" (provider default), "off", "low", "medium" or "high". Ignored for
	// models that do not support reasoning.
	ClassifierReasoning string            `json:"classifier_reasoning,omitempty"`
	Approvals           map[string]string `json:"approvals,omitempty"`
	Prices              map[string]Price  `json:"prices,omitempty"`
	MCPServers          []MCPServer       `json:"mcp_servers,omitempty"`
	// SSHApprovals sets how ssh_exec is approved per gateway login: "ask"
	// (always prompt) or "auto" (never prompt). A login with no entry follows
	// the ssh_exec tool policy, which defaults to "smart" (the classifier).
	SSHApprovals map[string]string `json:"ssh_approvals,omitempty"`
	// Secrets are named credentials the model can use but never read. They
	// live only in this encrypted blob and are never sent to the model, the
	// workspace or the browser.
	Secrets map[string]Secret `json:"secrets,omitempty"`
	// Notify is where push notifications go.
	Notify NotifyConfig `json:"notify,omitempty"`
}

// NotifyConfig is an ntfy topic (or any webhook that takes a text POST).
type NotifyConfig struct {
	URL   string `json:"url,omitempty"`
	Token string `json:"token,omitempty"`
	// PublicURL is the address this Jammy is opened at, used for the link in
	// a notification.
	PublicURL string `json:"public_url,omitempty"`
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
	"browser_open":       "ask",
	"browser_read":       "auto",
	"browser_click":      "ask",
	"browser_fill":       "ask",
	"attach_file":        "auto",
	"show_card":          "auto",
	"vision_analyze":     "auto",
	"ocr_extract":        "auto",
	"audio_transcribe":   "auto",
	"audio_speak":        "auto",
	"mcp_list_resources": "auto",
	"mcp_read_resource":  "auto",
	"ssh_hosts":          "auto",
	"ssh_exec":           "smart",
	"secret_list":        "auto",
	"http_request":       "ask",
	// Scheduled prompts run later without the user watching.
	"schedule_list":   "auto",
	"schedule_create": "ask",
	"schedule_delete": "ask",
	"previous_report": "auto",
	"app_list":        "auto",
	"app_read":        "auto",
	"app_save":        "auto",
	"memory_append":   "ask",
	"memory_replace":  "ask",
	"memory_move":     "ask",
	"skill_save":      "ask",
	"goal_list":       "auto",
	"goal_create":     "ask",
	"goal_update":     "ask",
	"goal_progress":   "auto",
}

// GoalReasoningHighest is the default GoalReasoning.
const GoalReasoningHighest = "highest"

// GoalReasoningEffort returns the effective GoalReasoning.
func (rc *RuntimeConfig) GoalReasoningEffort() string {
	if rc == nil || rc.GoalReasoning == "" {
		return GoalReasoningHighest
	}
	return rc.GoalReasoning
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
	rc := &RuntimeConfig{Providers: map[string]Provider{}}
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

const (
	DefaultGoalSteps         = 50
	DefaultGoalExtendSteps   = 10
	DefaultGoalMaxExtensions = 10
	DefaultHeartbeatMinutes  = 15
)

// Heartbeat returns the effective HeartbeatMinutes; 0 means it is off.
func (rc *RuntimeConfig) Heartbeat() int {
	if rc == nil || rc.HeartbeatMinutes == nil {
		return DefaultHeartbeatMinutes
	}
	return *rc.HeartbeatMinutes
}

// GoalLimits returns the effective goal-mode step cap, extension size and
// maximum number of extensions, applying defaults for unset values.
func (rc *RuntimeConfig) GoalLimits() (steps, extend, maxExtensions int) {
	steps, extend, maxExtensions = DefaultGoalSteps, DefaultGoalExtendSteps, DefaultGoalMaxExtensions
	if rc == nil {
		return
	}
	if rc.GoalSteps > 0 {
		steps = rc.GoalSteps
	}
	if rc.GoalExtendSteps > 0 {
		extend = rc.GoalExtendSteps
	}
	if rc.GoalMaxExtensions > 0 {
		maxExtensions = rc.GoalMaxExtensions
	}
	return
}

var secretNameRe = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_]{0,63}$`)

// ValidSecretName reports whether name is usable as {{secret:NAME}}.
func ValidSecretName(name string) bool { return secretNameRe.MatchString(name) }

// NormalizeSecretHost lowercases a host pattern and checks it: a bare hostname
// ("api.example.com") or a subdomain wildcard ("*.example.com"), no scheme,
// port, path or lone wildcard.
func NormalizeSecretHost(raw string) (string, bool) {
	h := strings.ToLower(strings.TrimSpace(raw))
	base := strings.TrimPrefix(h, "*.")
	if base == "" || len(h) > 253 || !strings.Contains(base, ".") {
		return "", false
	}
	for _, r := range base {
		if !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '-' || r == '.') {
			return "", false
		}
	}
	if strings.HasPrefix(base, ".") || strings.HasSuffix(base, ".") || strings.Contains(base, "..") {
		return "", false
	}
	return h, true
}

// AllowsHost reports whether the secret may be sent to host.
func (s Secret) AllowsHost(host string) bool {
	host = strings.ToLower(strings.TrimSuffix(host, "."))
	for _, p := range s.Hosts {
		if p == host {
			return true
		}
		if suffix, ok := strings.CutPrefix(p, "*."); ok && strings.HasSuffix(host, "."+suffix) {
			return true
		}
	}
	return false
}
