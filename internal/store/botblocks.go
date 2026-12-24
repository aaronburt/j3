package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"
)

// The bot block list holds the sites that turned Jammy away as a bot. It is
// kept as one settings value.
const (
	botBlocksKey = "bot_blocklist"
	maxBotBlocks = 500
)

type BotBlock struct {
	Host    string    `json:"host"`
	AddedAt time.Time `json:"added_at"`
}

// botHost treats example.com, www.example.com and EXAMPLE.com. as one site.
func botHost(host string) string {
	return strings.TrimPrefix(strings.TrimRight(strings.ToLower(strings.TrimSpace(host)), "."), "www.")
}

type rowQueryer interface {
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

func readBotBlocks(ctx context.Context, q rowQueryer) ([]BotBlock, error) {
	var raw []byte
	err := q.QueryRowContext(ctx, `SELECT value_blob FROM settings WHERE key = ?`, botBlocksKey).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []BotBlock
	err = json.Unmarshal(raw, &out)
	return out, err
}

// BotBlocks lists the sites on the bot block list, oldest first.
func (s *Store) BotBlocks(ctx context.Context) ([]BotBlock, error) {
	return readBotBlocks(ctx, s.db)
}

func (s *Store) IsBotBlocked(ctx context.Context, host string) (bool, error) {
	list, err := s.BotBlocks(ctx)
	if err != nil {
		return false, err
	}
	host = botHost(host)
	return slices.ContainsFunc(list, func(b BotBlock) bool { return b.Host == host }), nil
}

func (s *Store) editBotBlocks(ctx context.Context, edit func([]BotBlock) []BotBlock) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	list, err := readBotBlocks(ctx, tx)
	if err != nil {
		return err
	}
	raw, err := json.Marshal(edit(list))
	if err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx,
		`INSERT INTO settings (key, value_blob) VALUES (?, ?)
		 ON CONFLICT(key) DO UPDATE SET value_blob = excluded.value_blob, updated_at = CURRENT_TIMESTAMP`,
		botBlocksKey, raw); err != nil {
		return err
	}
	return tx.Commit()
}

// AddBotBlock puts host on the list. When the list is full the oldest goes.
func (s *Store) AddBotBlock(ctx context.Context, host string) error {
	host = botHost(host)
	if host == "" {
		return errors.New("empty host")
	}
	return s.editBotBlocks(ctx, func(list []BotBlock) []BotBlock {
		if slices.ContainsFunc(list, func(b BotBlock) bool { return b.Host == host }) {
			return list
		}
		list = append(list, BotBlock{Host: host, AddedAt: time.Now().UTC()})
		return list[max(0, len(list)-maxBotBlocks):]
	})
}

func (s *Store) RemoveBotBlock(ctx context.Context, host string) error {
	host = botHost(host)
	return s.editBotBlocks(ctx, func(list []BotBlock) []BotBlock {
		return slices.DeleteFunc(list, func(b BotBlock) bool { return b.Host == host })
	})
}
