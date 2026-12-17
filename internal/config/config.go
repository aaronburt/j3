package config

import (
	"errors"
	"os"
	"sync/atomic"
)

type Env struct {
	MasterKey   []byte
	AccessToken string
	DataDir     string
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
	return Env{MasterKey: key, AccessToken: token, DataDir: dir}, nil
}

type Provider struct {
	Name             string   `json:"name"`
	APIKey           string   `json:"api_key"`
	BaseURL          string   `json:"base_url,omitempty"`
	Models           []string `json:"models,omitempty"`
	InputUSDPerMTok  float64  `json:"input_usd_per_mtok,omitempty"`
	OutputUSDPerMTok float64  `json:"output_usd_per_mtok,omitempty"`
}

type MCPServer struct {
	Name    string            `json:"name"`
	URL     string            `json:"url"`
	Headers map[string]string `json:"headers,omitempty"`
}

type RuntimeConfig struct {
	Providers       map[string]Provider `json:"providers"`
	DefaultProvider string              `json:"default_provider"`
	DefaultModel    string              `json:"default_model"`
	Fallbacks       []string            `json:"fallbacks,omitempty"`
	MaxSteps        int                 `json:"max_steps"`
	Approvals       map[string]string   `json:"approvals,omitempty"`
	MCPServers      []MCPServer         `json:"mcp_servers,omitempty"`
}

var DefaultApprovals = map[string]string{
	"shell_exec":     "auto",
	"file_read":      "auto",
	"file_write":     "auto",
	"file_patch":     "auto",
	"file_search":    "auto",
	"memory_read":    "auto",
	"skill_load":     "auto",
	"session_search": "auto",
	"web_search":     "auto",
	"web_fetch":      "auto",
	"memory_append":  "ask",
	"memory_replace": "ask",
	"skill_save":     "ask",
}

func (rc *RuntimeConfig) Policy(tool string) string {
	if rc != nil {
		if v, ok := rc.Approvals[tool]; ok {
			switch v {
			case "auto", "ask", "deny":
				return v
			default:
				return "ask"
			}
		}
	}
	if v, ok := DefaultApprovals[tool]; ok {
		switch v {
		case "auto", "ask", "deny":
			return v
		}
	}
	return "ask"
}

var envProviders = []struct{ name, env string }{
	{"openai", "OPENAI_API_KEY"},
	{"anthropic", "ANTHROPIC_API_KEY"},
	{"gemini", "GEMINI_API_KEY"},
	{"opencode-go", "OPENCODE_API_KEY"},
}

func SeedRuntime() *RuntimeConfig {
	rc := &RuntimeConfig{Providers: map[string]Provider{}, MaxSteps: 25}
	for _, p := range envProviders {
		if key := os.Getenv(p.env); key != "" {
			rc.Providers[p.name] = Provider{Name: p.name, APIKey: key}
			if rc.DefaultProvider == "" {
				rc.DefaultProvider = p.name
			}
		}
	}
	rc.DefaultModel = os.Getenv("JAMMY_DEFAULT_MODEL")
	return rc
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
