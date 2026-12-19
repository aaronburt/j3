package config

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
)

var ErrNoRuntime = errors.New("runtime config not found")

type SettingsStore interface {
	SetSetting(ctx context.Context, key string, value []byte, encrypted bool) error
	GetSetting(ctx context.Context, key string) ([]byte, bool, error)
}

func Save(ctx context.Context, db SettingsStore, c *Cipher, rc *RuntimeConfig) error {
	if c == nil {
		return errors.New("cipher is required")
	}
	raw, err := json.Marshal(rc)
	if err != nil {
		return err
	}
	sealed, err := c.Seal(raw)
	if err != nil {
		return err
	}
	return db.SetSetting(ctx, "runtime", sealed, true)
}

func Load(ctx context.Context, db SettingsStore, c *Cipher) (*RuntimeConfig, error) {
	if c == nil {
		return nil, errors.New("cipher is required")
	}
	value, encrypted, err := db.GetSetting(ctx, "runtime")
	if err != nil {
		var nf interface{ NotFound() bool }
		if errors.As(err, &nf) && nf.NotFound() {
			return nil, fmt.Errorf("%w: %w", ErrNoRuntime, err)
		}
		return nil, err
	}
	if !encrypted {
		return nil, errors.New("runtime settings are not encrypted")
	}
	raw, err := c.Open(value)
	if err != nil {
		return nil, fmt.Errorf("decrypt runtime settings: %w", err)
	}
	rc := &RuntimeConfig{}
	if err := json.Unmarshal(raw, rc); err != nil {
		return nil, fmt.Errorf("decode runtime settings: %w", err)
	}
	if rc.Providers == nil {
		rc.Providers = map[string]Provider{}
	}
	rc.DefaultModel = NormalizeModelID(rc.DefaultProvider, rc.DefaultModel)
	rc.ClassifierModel = NormalizeModelRef(rc.ClassifierModel)
	rc.Media.Vision = NormalizeModelRef(rc.Media.Vision)
	rc.Media.OCR = NormalizeModelRef(rc.Media.OCR)
	rc.Media.AudioIn = NormalizeModelRef(rc.Media.AudioIn)
	rc.Media.AudioOut = NormalizeModelRef(rc.Media.AudioOut)
	for i, f := range rc.Fallbacks {
		rc.Fallbacks[i] = NormalizeModelRef(f)
	}
	return rc, nil
}

func ApplyEnvKeys(rc *RuntimeConfig) {
	if rc.Providers == nil {
		rc.Providers = map[string]Provider{}
	}
	for _, p := range envProviders {
		key := os.Getenv(p.env)
		if key == "" {
			continue
		}
		prov, ok := rc.Providers[p.name]
		if !ok {
			prov = Provider{Name: p.name}
		}
		prov.APIKey = key
		rc.Providers[p.name] = prov
	}
}
