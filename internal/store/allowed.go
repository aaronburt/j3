package store

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"time"
)

const (
	allowedKey = "allowed_scripts"
	maxAllowed = 100
)

// AllowedScript is a script the user chose to always allow. Hash covers what
// runs, so an edited script no longer matches.
type AllowedScript struct {
	Hash    string    `json:"hash"`
	Label   string    `json:"label"`
	AddedAt time.Time `json:"added_at"`
}

func (s *Store) AllowedScripts(ctx context.Context) ([]AllowedScript, error) {
	raw, _, err := s.GetSetting(ctx, allowedKey)
	if errors.Is(err, ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var list []AllowedScript
	return list, json.Unmarshal(raw, &list)
}

func (s *Store) IsScriptAllowed(ctx context.Context, hash string) (bool, error) {
	list, err := s.AllowedScripts(ctx)
	return slices.ContainsFunc(list, func(a AllowedScript) bool { return a.Hash == hash }), err
}

// editAllowed rewrites the list. The store has one connection, so the lock
// only has to keep two edits from reading the same list.
func (s *Store) editAllowed(ctx context.Context, edit func([]AllowedScript) []AllowedScript) error {
	s.allowedMu.Lock()
	defer s.allowedMu.Unlock()
	list, err := s.AllowedScripts(ctx)
	if err != nil {
		return err
	}
	raw, err := json.Marshal(edit(list))
	if err != nil {
		return err
	}
	return s.SetSetting(ctx, allowedKey, raw, false)
}

// AllowScript adds hash to the list. When the list is full the oldest goes. An
// entry with the same label is an earlier version of the script, so it goes too.
func (s *Store) AllowScript(ctx context.Context, hash, label string) error {
	return s.editAllowed(ctx, func(list []AllowedScript) []AllowedScript {
		list = slices.DeleteFunc(list, func(a AllowedScript) bool { return a.Hash == hash || a.Label == label })
		list = append(list, AllowedScript{Hash: hash, Label: label, AddedAt: time.Now().UTC()})
		return list[max(0, len(list)-maxAllowed):]
	})
}

func (s *Store) RemoveAllowedScript(ctx context.Context, hash string) error {
	return s.editAllowed(ctx, func(list []AllowedScript) []AllowedScript {
		return slices.DeleteFunc(list, func(a AllowedScript) bool { return a.Hash == hash })
	})
}
