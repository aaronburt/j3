package agent

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"

	"github.com/aaronburt/j3/internal/web"
)

const defaultWebSearchCount = 5

type fetcher interface {
	Fetch(ctx context.Context, url string) (web.Page, error)
}

var _ fetcher = (*web.Fetcher)(nil)

type sessionKey struct{}

func withSession(ctx context.Context, sessionID string) context.Context {
	return context.WithValue(ctx, sessionKey{}, sessionID)
}

func sessionIDFromContext(ctx context.Context) string {
	id, _ := ctx.Value(sessionKey{}).(string)
	return id
}

func parseWithoutFragment(raw string) (*url.URL, bool) {
	u, err := url.Parse(raw)
	if err != nil {
		return nil, false
	}
	u.Fragment = ""
	u.RawFragment = ""
	return u, true
}

func normalizeURL(raw string) (string, bool) {
	u, ok := parseWithoutFragment(raw)
	if !ok || u.Scheme == "" || u.Host == "" {
		return "", false
	}
	return u.String(), true
}

func (a *Agent) rememberSource(sessionID, rawURL string) {
	key, ok := normalizeURL(rawURL)
	if !ok {
		return
	}
	a.sourceMu.Lock()
	defer a.sourceMu.Unlock()
	if a.sourced == nil {
		a.sourced = map[string]map[string]struct{}{}
	}
	if a.sourced[sessionID] == nil {
		a.sourced[sessionID] = map[string]struct{}{}
	}
	a.sourced[sessionID][key] = struct{}{}
}

func (a *Agent) isSourced(sessionID, rawURL string) bool {
	key, ok := normalizeURL(rawURL)
	if !ok {
		return false
	}
	a.sourceMu.Lock()
	defer a.sourceMu.Unlock()
	_, ok = a.sourced[sessionID][key]
	return ok
}

func webSearch(ctx context.Context, a *Agent, raw json.RawMessage, _ string) (string, error) {
	if a.Search == nil {
		return "", errors.New("web search is not available")
	}
	var args struct {
		Query string `json:"query"`
		Count int    `json:"count"`
	}
	if err := json.Unmarshal(raw, &args); err != nil {
		return "", err
	}
	count := args.Count
	if count <= 0 {
		count = defaultWebSearchCount
	}
	results, err := a.Search.Search(ctx, args.Query, count)
	if err != nil {
		return "", err
	}
	sid := sessionIDFromContext(ctx)
	for _, r := range results {
		a.rememberSource(sid, r.URL)
	}
	return web.FormatResults(results), nil
}

func webFetch(ctx context.Context, a *Agent, raw json.RawMessage, _ string) (string, error) {
	if a.Fetch == nil {
		return "", errors.New("web fetch is not available")
	}
	var args struct {
		URL string `json:"url"`
	}
	if err := json.Unmarshal(raw, &args); err != nil {
		return "", err
	}
	u, ok := parseWithoutFragment(args.URL)
	if !ok {
		return "", errors.New("invalid url")
	}
	page, err := a.Fetch.Fetch(ctx, u.String())
	if err != nil {
		if errors.Is(err, web.ErrBlocked) {
			return "blocked by bot protection: " + u.Hostname(), nil
		}
		return "", err
	}
	return web.FormatPage(page), nil
}

func fetchURLArg(arguments string) (string, bool) {
	var args struct {
		URL string `json:"url"`
	}
	if err := json.Unmarshal([]byte(arguments), &args); err != nil || args.URL == "" {
		return "", false
	}
	return args.URL, true
}
