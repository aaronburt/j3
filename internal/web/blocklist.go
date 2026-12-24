package web

import (
	"context"
	"fmt"
	"log"
	"slices"
	"strings"
)

// BlockList remembers the sites that turned Jammy away as a bot, so that they
// are not tried again.
type BlockList interface {
	IsBotBlocked(ctx context.Context, host string) (bool, error)
	AddBotBlock(ctx context.Context, host string) error
}

// denialPhrases are what bot walls without a known challenge script say. They
// only count together with a refusing status code.
var denialPhrases = []string{
	"are you a robot", "are you a human", "verify you are human", "verify you are a human",
	"bot detected", "automated access", "automated requests", "unusual traffic from your",
	"pardon our interruption", "sorry, you have been blocked", "errors.edgesuite.net",
}

const denialMarker = `<div class="bot-denial"></div>`

func saysBot(text string) bool {
	text = strings.ToLower(text)
	return slices.ContainsFunc(denialPhrases, func(p string) bool { return strings.Contains(text, p) })
}

// BotDenial reports a response that refuses the caller for being a bot.
func BotDenial(status int, body string) bool {
	return isChallenge(status, "", body) || refusing(status) && saysBot(body)
}

func refusing(status int) bool {
	return status == 403 || status == 429 || status == 503
}

// ListedError is the refusal for a site already on the block list. It wraps
// ErrBlocked.
func ListedError(host string) error {
	return fmt.Errorf("%w: %s (on your bot block list, so it was not visited)", ErrBlocked, host)
}

// checkListed refuses a listed host. A list that cannot be read refuses too.
func checkListed(ctx context.Context, list BlockList, host string) error {
	if list == nil {
		return nil
	}
	listed, err := list.IsBotBlocked(ctx, host)
	if err != nil {
		return fmt.Errorf("read the bot block list: %w", err)
	}
	if listed {
		return ListedError(host)
	}
	return nil
}

// denied lists host and returns the refusal for it.
func denied(ctx context.Context, list BlockList, host string) error {
	if list != nil {
		// The visit happened, so keep it even if the caller has given up.
		if err := list.AddBotBlock(context.WithoutCancel(ctx), host); err != nil {
			log.Printf("bot block list: add %s: %v", host, err)
		}
	}
	return fmt.Errorf("%w: %s", ErrBlocked, host)
}
