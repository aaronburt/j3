package agent

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/maximhq/bifrost/core/schemas"

	"github.com/aaronburt/j3/internal/config"
	"github.com/aaronburt/j3/internal/llm"
	"github.com/aaronburt/j3/internal/proxy"
	"github.com/aaronburt/j3/internal/web"
)

const (
	maxHTTPBody     = 1 << 20
	maxRequestBytes = 256 << 10
	httpTimeout     = 30 * time.Second
	untrustedClose  = "</untrusted_web_content>"
	secretNotice    = "Secrets: the user stored credentials you cannot read. Call secret_list for their names, then write {{secret:NAME}} in http_request's url, headers or body; core swaps in the real value and only for hosts the user allowed. Never ask the user to paste a key into chat. Never try to echo, print, log, reveal, encode, store or write a secret's value anywhere (replies, files, shell commands, memory, skills, or by sending it to a service that reflects it back such as an echo endpoint); do not try to recover it. Put a secret in an Authorization-style header, not in the url or body, unless the API requires it. Any other tool call that mentions {{secret:NAME}}, or that puts one outside a header, needs the user's explicit approval, so say why first."
)

var placeholderRe = regexp.MustCompile(`\{\{secret:([A-Za-z][A-Za-z0-9_]{0,63})\}\}`)

func init() {
	toolTable["secret_list"] = tool{
		def: def("secret_list", "List the names and allowed hosts of secrets the user stored. Values are never shown to you; use them as {{secret:NAME}} in http_request.", nil),
		run: secretList,
	}
	toolTable["http_request"] = tool{
		def: def("http_request", "Make an HTTPS request from core (not the sandbox). Write {{secret:NAME}} anywhere in url, headers or body to use a stored secret without seeing it; it is only substituted for hosts the user allowed for that secret. Redirects are not followed. The response is wrapped as untrusted and any secret value in it is masked.", []string{"method", "url"},
			schemas.KV("method", str("GET, POST, PUT, PATCH or DELETE")),
			schemas.KV("url", str("https URL, may contain {{secret:NAME}}")),
			schemas.KV("headers", map[string]any{"type": "object", "description": "Header names to values, may contain {{secret:NAME}}", "additionalProperties": map[string]any{"type": "string"}}),
			schemas.KV("body", str("Request body, may contain {{secret:NAME}}"))),
		run: httpRequest,
	}
	toolOrder = append(toolOrder, "secret_list", "http_request")
}

func (a *Agent) secrets() map[string]config.Secret {
	if a.Config == nil {
		return nil
	}
	return a.Config.Load().Secrets
}

func secretList(_ context.Context, a *Agent, _ json.RawMessage, _ string) (string, error) {
	secs := a.secrets()
	if len(secs) == 0 {
		return "No secrets are stored. Ask the user to add one under Settings > Secrets; never ask them to paste it in chat.", nil
	}
	names := make([]string, 0, len(secs))
	for n := range secs {
		names = append(names, n)
	}
	sort.Strings(names)
	var b strings.Builder
	for _, n := range names {
		fmt.Fprintf(&b, "%s: allowed hosts %s\n", n, strings.Join(secs[n].Hosts, ", "))
	}
	return b.String(), nil
}

// secretVariants returns every form of a secret worth masking in output.
func secretVariants(v string) []string {
	out := []string{v}
	for _, e := range []string{
		base64.StdEncoding.EncodeToString([]byte(v)),
		base64.RawStdEncoding.EncodeToString([]byte(v)),
		base64.URLEncoding.EncodeToString([]byte(v)),
		url.QueryEscape(v),
		url.PathEscape(v),
	} {
		if e != v {
			out = append(out, e)
		}
	}
	return out
}

// redactSecrets masks stored secret values, and common encodings of them, in s.
func redactSecrets(secs map[string]config.Secret, s string) string {
	for name, sec := range secs {
		if sec.Value == "" {
			continue
		}
		for _, v := range secretVariants(sec.Value) {
			s = strings.ReplaceAll(s, v, "[secret:"+name+"]")
		}
	}
	return s
}

func (a *Agent) httpClient() *http.Client {
	if a.HTTPClient != nil {
		return a.HTTPClient
	}
	return &http.Client{
		Timeout: httpTimeout,
		Transport: &http.Transport{
			DialContext:         proxy.SafeDialContext,
			Proxy:               nil,
			TLSHandshakeTimeout: 10 * time.Second,
		},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

// substitute replaces {{secret:NAME}} in s, refusing unknown secrets and
// secrets not allowed for host.
func substitute(secs map[string]config.Secret, host, s string) (string, error) {
	var err error
	out := placeholderRe.ReplaceAllStringFunc(s, func(m string) string {
		name := placeholderRe.FindStringSubmatch(m)[1]
		sec, ok := secs[name]
		if !ok {
			err = fmt.Errorf("unknown secret %q (see secret_list)", name)
			return m
		}
		if !sec.AllowsHost(host) {
			err = fmt.Errorf("secret %q is not allowed for host %s; the user can allow it in Settings > Secrets", name, host)
			return m
		}
		return sec.Value
	})
	return out, err
}

func httpRequest(ctx context.Context, a *Agent, raw json.RawMessage, _ string) (string, error) {
	var in struct {
		Method  string            `json:"method"`
		URL     string            `json:"url"`
		Headers map[string]string `json:"headers"`
		Body    string            `json:"body"`
	}
	if err := json.Unmarshal(raw, &in); err != nil {
		return "", err
	}
	method := strings.ToUpper(strings.TrimSpace(in.Method))
	switch method {
	case "GET", "POST", "PUT", "PATCH", "DELETE":
	default:
		return "", errors.New("method must be GET, POST, PUT, PATCH or DELETE")
	}
	if len(in.Body) > maxRequestBytes || len(in.Headers) > 32 {
		return "", errors.New("request too large")
	}
	u, err := url.Parse(in.URL)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || strings.Contains(u.Host, "{{") || u.User != nil {
		return "", errors.New("url must be an absolute https URL with a literal host")
	}
	host := strings.ToLower(u.Hostname())
	// A request signed with the user's own key is not passing for a visitor,
	// so the bot block list does not apply to it.
	signed := false
	for _, v := range in.Headers {
		signed = signed || strings.Contains(v, "{{secret:")
	}
	if !signed && a.Store != nil {
		listed, err := a.Store.IsBotBlocked(ctx, host)
		if err != nil {
			return "", fmt.Errorf("read the bot block list: %w", err)
		}
		if listed {
			return web.ListedError(host).Error(), nil
		}
	}
	secs := a.secrets()
	full, err := substitute(secs, host, in.URL)
	if err != nil {
		return "", err
	}
	if u2, perr := url.Parse(full); perr != nil || strings.ToLower(u2.Hostname()) != host || u2.User != nil {
		return "", errors.New("a secret changed the request host; refused")
	}
	body, err := substitute(secs, host, in.Body)
	if err != nil {
		return "", err
	}
	req, err := http.NewRequestWithContext(ctx, method, full, strings.NewReader(body))
	if err != nil {
		return "", errors.New("invalid request")
	}
	for k, v := range in.Headers {
		if strings.EqualFold(k, "host") {
			continue
		}
		val, err := substitute(secs, host, v)
		if err != nil {
			return "", err
		}
		if strings.ContainsAny(k+val, "\r\n") {
			return "", errors.New("header contains a newline")
		}
		req.Header.Set(k, val)
	}
	resp, err := a.httpClient().Do(req)
	if err != nil {
		// the transport error can echo the URL, which holds the secret value
		return "", errors.New(redactSecrets(secs, err.Error()))
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxHTTPBody))
	if err != nil {
		return "", errors.New(redactSecrets(secs, err.Error()))
	}
	text := string(data)
	if !signed && web.BotDenial(resp.StatusCode, text) {
		if a.Store != nil {
			if err := a.Store.AddBotBlock(context.WithoutCancel(ctx), host); err != nil {
				log.Printf("bot block list: add %s: %v", host, err)
			}
		}
		return fmt.Sprintf("%v: %s", web.ErrBlocked, host), nil
	}
	if loc := resp.Header.Get("Location"); loc != "" {
		text = "Location: " + loc + "\n" + text
	}
	text = redactSecrets(secs, Truncate(text))
	text = strings.ReplaceAll(text, untrustedClose, `<\/untrusted_web_content>`)
	return fmt.Sprintf("HTTP %d %s\nContent-Type: %s\n<untrusted_web_content source=%q>\n%s\n%s", resp.StatusCode, http.StatusText(resp.StatusCode), resp.Header.Get("Content-Type"), host, text, untrustedClose), nil
}

// secretGate reports why a tool call must be approved by the user whatever the
// tool policy says, or "" when it needs no extra approval. Core only ever
// substitutes a secret into an http_request header, so a placeholder anywhere
// else is an attempt to echo, store or leak one, and a literal value in the
// arguments means the model somehow learned it.
func (a *Agent) secretGate(tc llm.ToolCall) string {
	secs := a.secrets()
	if len(secs) == 0 {
		return ""
	}
	if tc.Name == "secret_list" {
		return ""
	}
	if tc.Name == "http_request" {
		var in struct {
			URL     string `json:"url"`
			Body    string `json:"body"`
			Headers map[string]string
		}
		if json.Unmarshal([]byte(tc.Arguments), &in) == nil {
			if placeholderRe.MatchString(in.URL) || placeholderRe.MatchString(in.Body) {
				return "puts a secret in the url or body instead of a header, where it can be logged or echoed back"
			}
		}
		for _, sec := range secs {
			if sec.Value != "" && strings.Contains(tc.Arguments, sec.Value) {
				return "contains a literal secret value"
			}
		}
		return ""
	}
	if strings.Contains(tc.Arguments, "{{secret:") {
		return "mentions a secret placeholder outside http_request headers, which could echo or store it"
	}
	for _, sec := range secs {
		for _, v := range secretVariants(sec.Value) {
			if v != "" && strings.Contains(tc.Arguments, v) {
				return "contains a literal secret value"
			}
		}
	}
	return ""
}
