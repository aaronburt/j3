package config

import (
	"bytes"
	"encoding/base64"
	"encoding/hex"
	"strings"
	"testing"
)

func TestParseMasterKey(t *testing.T) {
	raw := bytes.Repeat([]byte{7}, 32)
	good := []string{
		hex.EncodeToString(raw),
		base64.StdEncoding.EncodeToString(raw),
		base64.RawURLEncoding.EncodeToString(raw),
		"  " + hex.EncodeToString(raw) + "\n",
	}
	for _, s := range good {
		got, err := ParseMasterKey(s)
		if err != nil || !bytes.Equal(got, raw) {
			t.Errorf("%q: %v", s, err)
		}
	}
	for _, s := range []string{"", "short", hex.EncodeToString(raw[:16]), strings.Repeat("z", 64)} {
		if _, err := ParseMasterKey(s); err == nil {
			t.Errorf("%q should fail", s)
		}
	}
}

func TestParseModelRef(t *testing.T) {
	cases := []struct {
		raw      string
		provider string
		model    string
		ok       bool
	}{
		{"openai/gpt-4o", "openai", "gpt-4o", true},
		{"openrouter/openai/gpt-4o", "openrouter", "openai/gpt-4o", true},
		{"opencode-go/opencode-go/glm-5.3", "opencode-go", "glm-5.3", true},
		{"OpenCode-Go/opencode-go/glm-5.3", "OpenCode-Go", "glm-5.3", true},
		{"openai/", "", "", false},
		{"openai/openai/", "", "", false},
		{"bad", "", "", false},
	}
	for _, tc := range cases {
		provider, model, ok := ParseModelRef(tc.raw)
		if provider != tc.provider || model != tc.model || ok != tc.ok {
			t.Errorf("%q: got (%q, %q, %v) want (%q, %q, %v)", tc.raw, provider, model, ok, tc.provider, tc.model, tc.ok)
		}
	}
}

func TestCipherRoundTrip(t *testing.T) {
	c, err := NewCipher(bytes.Repeat([]byte{1}, 32))
	if err != nil {
		t.Fatal(err)
	}
	a, _ := c.Seal([]byte("secret"))
	b, _ := c.Seal([]byte("secret"))
	if bytes.Equal(a, b) {
		t.Error("nonce reused")
	}
	got, err := c.Open(a)
	if err != nil || string(got) != "secret" {
		t.Fatalf("%q %v", got, err)
	}
	a[len(a)-1] ^= 1
	if _, err := c.Open(a); err == nil {
		t.Error("tampered ciphertext accepted")
	}
	if _, err := c.Open([]byte("x")); err == nil {
		t.Error("short ciphertext accepted")
	}
	other, _ := NewCipher(bytes.Repeat([]byte{2}, 32))
	good, _ := c.Seal([]byte("secret"))
	if _, err := other.Open(good); err == nil {
		t.Error("wrong key accepted")
	}
}

func TestLoadEnv(t *testing.T) {
	t.Setenv("JAMMY_MASTER_KEY", strings.Repeat("ab", 32))
	t.Setenv("JAMMY_ACCESS_TOKEN", "")
	if _, err := LoadEnv(); err == nil {
		t.Error("missing token accepted")
	}
	t.Setenv("JAMMY_ACCESS_TOKEN", "tok")
	t.Setenv("JAMMY_SEARXNG_URL", "")
	t.Setenv("JAMMY_BROWSER_CDP", "")
	e, err := LoadEnv()
	if err != nil || e.DataDir != "/data" || e.AccessToken != "tok" || e.SearxngURL != "" || e.BrowserCDP != "" {
		t.Fatalf("%+v %v", e, err)
	}
	t.Setenv("JAMMY_SEARXNG_URL", "http://jammy-search:8080")
	t.Setenv("JAMMY_BROWSER_CDP", "ws://jammy-browser:9222")
	e, err = LoadEnv()
	if err != nil || e.SearxngURL != "http://jammy-search:8080" || e.BrowserCDP != "ws://jammy-browser:9222" {
		t.Fatalf("%+v %v", e, err)
	}
	t.Setenv("JAMMY_MASTER_KEY", "bad")
	if _, err := LoadEnv(); err == nil {
		t.Error("bad key accepted")
	}
}

func TestLoadEnvSSHGateway(t *testing.T) {
	t.Setenv("JAMMY_MASTER_KEY", strings.Repeat("ab", 32))
	t.Setenv("JAMMY_ACCESS_TOKEN", "tok")
	t.Setenv("JAMMY_SSH_URL", "")
	t.Setenv("JAMMY_SSH_SECRET", "")
	if e, err := LoadEnv(); err != nil || e.SSHURL != "" || e.SSHSecret != "" {
		t.Fatalf("ssh should be off by default: %+v %v", e, err)
	}
	t.Setenv("JAMMY_SSH_URL", "http://jammy-ssh:8080/")
	if _, err := LoadEnv(); err == nil {
		t.Error("url without secret accepted")
	}
	t.Setenv("JAMMY_SSH_URL", "")
	t.Setenv("JAMMY_SSH_SECRET", "s")
	if _, err := LoadEnv(); err == nil {
		t.Error("secret without url accepted")
	}
	t.Setenv("JAMMY_SSH_URL", " http://jammy-ssh:8080/ ")
	e, err := LoadEnv()
	if err != nil || e.SSHURL != "http://jammy-ssh:8080/" || e.SSHSecret != "s" {
		t.Fatalf("%+v %v", e, err)
	}
}

func TestExplicitPolicy(t *testing.T) {
	var nilRC *RuntimeConfig
	if _, ok := nilRC.ExplicitPolicy("web_fetch"); ok {
		t.Fatal("nil config returned explicit policy")
	}
	rc := &RuntimeConfig{}
	if v, ok := rc.ExplicitPolicy("web_fetch"); ok || v != "" {
		t.Fatalf("missing override: %q %v", v, ok)
	}
	rc.Approvals = map[string]string{"web_fetch": "auto", "shell_exec": "deny", "file_read": "bogus"}
	cases := []struct {
		tool string
		want string
		ok   bool
	}{
		{"web_fetch", "auto", true},
		{"shell_exec", "deny", true},
		{"file_read", "ask", true},
		{"session_search", "", false},
	}
	for _, tc := range cases {
		v, ok := rc.ExplicitPolicy(tc.tool)
		if v != tc.want || ok != tc.ok {
			t.Errorf("%s: got %q %v want %q %v", tc.tool, v, ok, tc.want, tc.ok)
		}
	}
}

func TestSeedAndHolder(t *testing.T) {
	t.Setenv("OPENAI_API_KEY", "")
	t.Setenv("ANTHROPIC_API_KEY", "")
	t.Setenv("GEMINI_API_KEY", "")
	t.Setenv("OPENCODE_API_KEY", "oc-key")
	t.Setenv("JAMMY_MODEL_PRICES", "")
	rc, err := SeedRuntime()
	if err != nil {
		t.Fatal(err)
	}
	if rc.DefaultProvider != "opencode-go" || rc.Providers["opencode-go"].APIKey != "oc-key" || rc.MaxSteps != 25 {
		t.Fatalf("%+v", rc)
	}
	h := NewHolder(rc)
	next := &RuntimeConfig{MaxSteps: 3}
	h.Store(next)
	if h.Load() != next {
		t.Error("holder did not swap")
	}
}

func TestSeedRuntimeNormalizesDefaultModel(t *testing.T) {
	t.Setenv("OPENAI_API_KEY", "")
	t.Setenv("ANTHROPIC_API_KEY", "")
	t.Setenv("GEMINI_API_KEY", "")
	t.Setenv("OPENCODE_API_KEY", "oc-key")
	t.Setenv("JAMMY_MODEL_PRICES", "")
	t.Setenv("JAMMY_DEFAULT_MODEL", "opencode-go/opencode-go/glm-5.3")
	rc, err := SeedRuntime()
	if err != nil {
		t.Fatal(err)
	}
	if rc.DefaultProvider != "opencode-go" || rc.DefaultModel != "glm-5.3" {
		t.Fatalf("default provider/model = %q/%q", rc.DefaultProvider, rc.DefaultModel)
	}
}

func TestSeedRuntimePrices(t *testing.T) {
	cases := []struct {
		name    string
		raw     string
		want    map[string]Price
		fail    bool
		errText string
	}{
		{name: "empty", raw: "", want: nil},
		{name: "valid", raw: `{"opencode-go/glm-5.1":{"in_usd_per_mtok":0.6,"out_usd_per_mtok":2.2}}`, want: map[string]Price{"opencode-go/glm-5.1": {InUSDPerMTok: 0.6, OutUSDPerMTok: 2.2}}},
		{name: "multiple", raw: `{"openai/gpt":{ "in_usd_per_mtok": 1, "out_usd_per_mtok": 2 },"anthropic/c":{ "in_usd_per_mtok": 3, "out_usd_per_mtok": 4 }}`, want: map[string]Price{"openai/gpt": {InUSDPerMTok: 1, OutUSDPerMTok: 2}, "anthropic/c": {InUSDPerMTok: 3, OutUSDPerMTok: 4}}},
		{name: "invalid json", raw: `{"opencode-go/glm-5.1":`, fail: true, errText: "JAMMY_MODEL_PRICES"},
		{name: "not an object", raw: `["x"]`, fail: true, errText: "JAMMY_MODEL_PRICES"},
		{name: "trailing garbage", raw: `{} {}`, fail: true, errText: "JAMMY_MODEL_PRICES"},
		{name: "negative input", raw: `{"opencode-go/glm-5.1":{"in_usd_per_mtok":-1,"out_usd_per_mtok":2.2}}`, fail: true, errText: "negative price"},
		{name: "negative output", raw: `{"opencode-go/glm-5.1":{"in_usd_per_mtok":0.6,"out_usd_per_mtok":-2.2}}`, fail: true, errText: "negative price"},
		{name: "zero prices", raw: `{"openai/free":{"in_usd_per_mtok":0,"out_usd_per_mtok":0}}`, want: map[string]Price{"openai/free": {}}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("JAMMY_MODEL_PRICES", tc.raw)
			rc, err := SeedRuntime()
			if tc.fail {
				if err == nil {
					t.Fatalf("expected error for %q", tc.raw)
				}
				if tc.errText != "" && !strings.Contains(err.Error(), tc.errText) {
					t.Fatalf("error %q missing %q", err.Error(), tc.errText)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if len(rc.Prices) != len(tc.want) {
				t.Fatalf("prices %+v want %+v", rc.Prices, tc.want)
			}
			for k, v := range tc.want {
				if rc.Prices[k] != v {
					t.Fatalf("prices[%q] = %+v want %+v", k, rc.Prices[k], v)
				}
			}
		})
	}
}

func TestApplyEnvPrices(t *testing.T) {
	t.Setenv("JAMMY_MODEL_PRICES", `{"openai/gpt-4o":{"in_usd_per_mtok":1.5,"out_usd_per_mtok":2.5}}`)
	rc := &RuntimeConfig{Prices: map[string]Price{"saved/model": {InUSDPerMTok: 1, OutUSDPerMTok: 1}}}
	if err := ApplyEnvPrices(rc); err != nil {
		t.Fatal(err)
	}
	if rc.Prices["openai/gpt-4o"].OutUSDPerMTok != 2.5 || rc.Prices["saved/model"].InUSDPerMTok != 1 {
		t.Fatalf("prices %+v", rc.Prices)
	}
	t.Setenv("JAMMY_MODEL_PRICES", "")
	rc2 := &RuntimeConfig{Prices: map[string]Price{"keep/model": {InUSDPerMTok: 3, OutUSDPerMTok: 4}}}
	if err := ApplyEnvPrices(rc2); err != nil || len(rc2.Prices) != 1 || rc2.Prices["keep/model"].InUSDPerMTok != 3 {
		t.Fatalf("saved prices changed: %+v %v", rc2.Prices, err)
	}
	for _, raw := range []string{`not json`, `{"x/y":{"in_usd_per_mtok":-1}}`} {
		t.Setenv("JAMMY_MODEL_PRICES", raw)
		if err := ApplyEnvPrices(&RuntimeConfig{}); err == nil {
			t.Fatalf("expected error for %q", raw)
		}
	}
}
