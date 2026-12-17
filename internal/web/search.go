package web

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"
	"unicode"
)

const (
	maxResponseBytes = 1 << 20
	maxTitleRunes    = 200
	maxSnippetRunes  = 400
	maxQueryRunes    = 300
	maxURLBytes      = 2048
	searchTimeout    = 10 * time.Second
)

type Result struct {
	Title   string
	URL     string
	Snippet string
}

type Searcher struct {
	BaseURL string
	HTTP    *http.Client
}

func (s *Searcher) Search(ctx context.Context, query string, count int) ([]Result, error) {
	q := strings.TrimSpace(query)
	if q == "" {
		return nil, errors.New("empty search query")
	}
	if len([]rune(q)) > maxQueryRunes {
		return nil, errors.New("search query too long")
	}
	if count < 1 {
		count = 1
	}
	if count > 10 {
		count = 10
	}

	base, err := url.Parse(s.BaseURL)
	if err != nil {
		return nil, fmt.Errorf("invalid search base url: %w", err)
	}
	if base.Scheme != "http" && base.Scheme != "https" || base.Host == "" {
		return nil, errors.New("invalid search base url")
	}
	base.Path = strings.TrimRight(base.Path, "/") + "/search"
	params := url.Values{}
	params.Set("q", q)
	params.Set("format", "json")
	base.RawQuery = params.Encode()

	reqCtx, cancel := context.WithTimeout(ctx, searchTimeout)
	defer cancel()

	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, base.String(), nil)
	if err != nil {
		return nil, fmt.Errorf("build search request: %w", err)
	}

	client := &http.Client{}
	if s.HTTP != nil {
		copied := *s.HTTP
		client = &copied
	}
	client.CheckRedirect = func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}

	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("search request failed: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("search returned status %d", resp.StatusCode)
	}
	ct := resp.Header.Get("Content-Type")
	if !strings.HasPrefix(ct, "application/json") {
		return nil, fmt.Errorf("unexpected search content type %q", ct)
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes+1))
	if err != nil {
		return nil, fmt.Errorf("read search response: %w", err)
	}
	if len(body) > maxResponseBytes {
		return nil, errors.New("search response too large")
	}

	var payload struct {
		Results []struct {
			Title   string `json:"title"`
			URL     string `json:"url"`
			Content string `json:"content"`
		} `json:"results"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return nil, fmt.Errorf("decode search response: %w", err)
	}

	out := make([]Result, 0, count)
	for _, r := range payload.Results {
		if len(out) >= count {
			break
		}
		if len(r.URL) > maxURLBytes {
			continue
		}
		u, err := url.Parse(r.URL)
		if err != nil {
			continue
		}
		if (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			continue
		}
		out = append(out, Result{
			Title:   truncateRunes(sanitize(r.Title), maxTitleRunes),
			URL:     sanitize(r.URL),
			Snippet: truncateRunes(sanitize(r.Content), maxSnippetRunes),
		})
	}
	return out, nil
}

func sanitize(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		switch {
		case r == '\n':
			b.WriteByte(' ')
		case unicode.IsControl(r) || (r >= 0x80 && r <= 0x9F):
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

func truncateRunes(s string, max int) string {
	rs := []rune(s)
	if len(rs) <= max {
		return s
	}
	return string(rs[:max])
}

var closingTag = regexp.MustCompile(`(?i)</untrusted_web_content\s*>`)

func escapeUntrusted(s string) string {
	return closingTag.ReplaceAllString(s, `<\/untrusted_web_content>`)
}

func FormatResults(rs []Result) string {
	if len(rs) == 0 {
		return "no results"
	}
	var b strings.Builder
	b.WriteString("<untrusted_web_content source=\"search\">\n")
	for i, r := range rs {
		fmt.Fprintf(&b, "%d. %s\n   %s\n   %s\n", i+1, escapeUntrusted(r.Title), escapeUntrusted(r.URL), escapeUntrusted(r.Snippet))
	}
	b.WriteString("</untrusted_web_content>")
	return b.String()
}
