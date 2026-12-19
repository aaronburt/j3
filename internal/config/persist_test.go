package config

import (
	"bytes"
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/aaronburt/j3/internal/store"
)

type memSetting struct {
	value     []byte
	encrypted bool
}

type memSettings struct {
	values map[string]memSetting
}

func (m *memSettings) SetSetting(_ context.Context, key string, value []byte, encrypted bool) error {
	if m.values == nil {
		m.values = map[string]memSetting{}
	}
	m.values[key] = memSetting{value: append([]byte(nil), value...), encrypted: encrypted}
	return nil
}

func (m *memSettings) GetSetting(_ context.Context, key string) ([]byte, bool, error) {
	s, ok := m.values[key]
	if !ok {
		return nil, false, store.ErrNotFound
	}
	return append([]byte(nil), s.value...), s.encrypted, nil
}

type failingSettings struct {
	err error
}

func (f failingSettings) SetSetting(context.Context, string, []byte, bool) error { return f.err }

func (f failingSettings) GetSetting(context.Context, string) ([]byte, bool, error) {
	return nil, false, f.err
}

func testRuntime() *RuntimeConfig {
	return &RuntimeConfig{
		Providers: map[string]Provider{
			"openai": {
				Name:    "openai",
				APIKey:  "sk-secret-1234563f9a",
				BaseURL: "https://api.openai.com/v1",
				Models:  []string{"gpt-4o", "gpt-4o-mini"},
			},
		},
		DefaultProvider: "openai",
		DefaultModel:    "gpt-4o",
		Fallbacks:       []string{"anthropic/claude"},
		MaxSteps:        25,
		Approvals:       map[string]string{"shell_exec": "ask"},
		Prices:          map[string]Price{"openai/gpt-4o": {InUSDPerMTok: 1.5, OutUSDPerMTok: 3}},
	}
}

func TestSaveLoadRoundTrip(t *testing.T) {
	ctx := context.Background()
	db := &memSettings{}
	c, err := NewCipher(bytes.Repeat([]byte{1}, 32))
	if err != nil {
		t.Fatal(err)
	}
	rc := testRuntime()
	if err := Save(ctx, db, c, rc); err != nil {
		t.Fatal(err)
	}
	raw, encrypted, err := db.GetSetting(ctx, "runtime")
	if err != nil || !encrypted || bytes.Contains(raw, []byte("sk-secret")) {
		t.Fatalf("stored encrypted=%v err=%v", encrypted, err)
	}
	got, err := Load(ctx, db, c)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, rc) {
		t.Fatalf("got %+v want %+v", got, rc)
	}
	other, err := NewCipher(bytes.Repeat([]byte{2}, 32))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Load(ctx, db, other); err == nil {
		t.Fatal("wrong key decrypted runtime settings")
	}
}

func TestLoadNormalizesLegacyModelRefs(t *testing.T) {
	ctx := context.Background()
	db := &memSettings{}
	c, err := NewCipher(bytes.Repeat([]byte{1}, 32))
	if err != nil {
		t.Fatal(err)
	}
	rc := testRuntime()
	rc.DefaultModel = "openai/openai/gpt-4o"
	rc.Media = MediaConfig{Vision: "openai/openai/gpt-4o", AudioIn: "openai/whisper-1"}
	rc.Fallbacks = []string{"anthropic/anthropic/claude"}
	if err := Save(ctx, db, c, rc); err != nil {
		t.Fatal(err)
	}
	got, err := Load(ctx, db, c)
	if err != nil {
		t.Fatal(err)
	}
	if got.DefaultModel != "gpt-4o" || got.Media.Vision != "openai/gpt-4o" || got.Media.AudioIn != "openai/whisper-1" || !reflect.DeepEqual(got.Fallbacks, []string{"anthropic/claude"}) {
		t.Fatalf("not normalized: %+v", got)
	}
}

func TestLoadMissingAndCorrupt(t *testing.T) {
	ctx := context.Background()
	c, err := NewCipher(bytes.Repeat([]byte{1}, 32))
	if err != nil {
		t.Fatal(err)
	}
	db := &memSettings{}
	got, err := Load(ctx, db, c)
	if got != nil || !errors.Is(err, ErrNoRuntime) || !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("got %v err %v", got, err)
	}
	sealed, err := c.Seal([]byte(`{"max_steps":5}`))
	if err != nil {
		t.Fatal(err)
	}
	db.values = map[string]memSetting{"runtime": {value: sealed, encrypted: false}}
	if _, err := Load(ctx, db, c); err == nil {
		t.Fatal("unencrypted settings accepted")
	}
	sealed[len(sealed)-1] ^= 1
	db.values["runtime"] = memSetting{value: sealed, encrypted: true}
	if _, err := Load(ctx, db, c); err == nil {
		t.Fatal("tampered settings accepted")
	}
	bad, err := c.Seal([]byte(`{`))
	if err != nil {
		t.Fatal(err)
	}
	db.values["runtime"] = memSetting{value: bad, encrypted: true}
	if _, err := Load(ctx, db, c); err == nil {
		t.Fatal("malformed settings accepted")
	}
	if err := Save(ctx, db, nil, testRuntime()); err == nil {
		t.Fatal("nil cipher accepted")
	}
}

func TestLoadPropagatesNonNotFoundErrors(t *testing.T) {
	ctx := context.Background()
	c, err := NewCipher(bytes.Repeat([]byte{1}, 32))
	if err != nil {
		t.Fatal(err)
	}
	boom := errors.New("disk io failed")
	got, err := Load(ctx, failingSettings{err: boom}, c)
	if got != nil || err != boom || errors.Is(err, ErrNoRuntime) || !errors.Is(err, boom) {
		t.Fatalf("got %v err %v", got, err)
	}
	wrapped := &memSettings{values: map[string]memSetting{"runtime": {value: []byte("x"), encrypted: true}}}
	if _, err := Load(ctx, wrapped, c); err == nil || errors.Is(err, ErrNoRuntime) {
		t.Fatalf("corrupt decrypt err %v", err)
	}
}

func TestApplyEnvKeys(t *testing.T) {
	t.Setenv("OPENAI_API_KEY", "")
	t.Setenv("ANTHROPIC_API_KEY", "")
	t.Setenv("GEMINI_API_KEY", "")
	t.Setenv("OPENCODE_API_KEY", "")
	rc := testRuntime()
	t.Setenv("OPENAI_API_KEY", "env-openai-key")
	t.Setenv("ANTHROPIC_API_KEY", "env-anthropic-key")
	ApplyEnvKeys(rc)
	openai := rc.Providers["openai"]
	if openai.APIKey != "env-openai-key" || openai.BaseURL != "https://api.openai.com/v1" || len(openai.Models) != 2 || rc.Prices["openai/gpt-4o"].InUSDPerMTok != 1.5 {
		t.Fatalf("openai %+v", openai)
	}
	anthropic, ok := rc.Providers["anthropic"]
	if !ok || anthropic.Name != "anthropic" || anthropic.APIKey != "env-anthropic-key" {
		t.Fatalf("anthropic %+v", anthropic)
	}
	if _, ok := rc.Providers["gemini"]; ok {
		t.Fatal("gemini should not be added without env")
	}
	rc.Providers = nil
	ApplyEnvKeys(rc)
	if rc.Providers["openai"].APIKey != "env-openai-key" {
		t.Fatalf("nil providers %+v", rc.Providers)
	}
}
