package web

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/chromedp/cdproto/browser"
	"github.com/chromedp/cdproto/network"
	"github.com/chromedp/chromedp"
	"github.com/chromedp/chromedp/remote"
)

const (
	maxURLBytes        = 2048
	headBytes          = 6 << 10
	tailBytes          = 10 << 10
	fetchTimeout       = 20 * time.Second
	networkIdleTimeout = 2 * time.Second
	networkIdleQuiet   = 500 * time.Millisecond
)

const challengeProbeTemplate = `(() => {
  var html = document.documentElement ? document.documentElement.outerHTML : "";
  if (html.includes("cf-chl")) return "<div class=\"cf-chl\"></div>";
  if (html.includes("challenge-platform")) return "<div class=\"challenge-platform\"></div>";
  var markers = ["captcha", "recaptcha", "hcaptcha", "turnstile"];
  var frames = document.querySelectorAll("iframe");
  for (var i = 0; i < frames.length; i++) {
    var src = (frames[i].getAttribute("src") || "").toLowerCase();
    for (var j = 0; j < markers.length; j++) {
      if (src.includes(markers[j])) return "<iframe src=\"" + markers[j] + "\">";
    }
  }
  var seen = ((document.title || "") + " " + (document.body ? document.body.innerText : "")).slice(0, 65536).toLowerCase();
  var phrases = DENIAL_PHRASES;
  for (var k = 0; k < phrases.length; k++) {
    if (seen.includes(phrases[k])) return DENIAL_MARKER;
  }
  return "";
})()`

var challengeProbeJS = strings.NewReplacer("DENIAL_PHRASES", jsValue(denialPhrases), "DENIAL_MARKER", jsValue(denialMarker)).Replace(challengeProbeTemplate)

func jsValue(v any) string {
	raw, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	return string(raw)
}

var (
	closingTag = regexp.MustCompile(`(?i)</\s*untrusted_web_content\b[^>]*>`)
	iframeTag  = regexp.MustCompile(`(?i)<iframe\b[^>]*>`)
	srcAttr    = regexp.MustCompile(`(?i)\bsrc\s*=\s*(?:"([^"]*)"|'([^']*)'|([^\s"'=<>]+))`)
	urlEscaper = strings.NewReplacer(`"`, "&quot;", `<`, "&lt;", `>`, "&gt;")
)

var ErrBlocked = errors.New("blocked by bot protection")

type Fetcher struct {
	CDPURL string
	// Blocks, when set, keeps the sites that turned Jammy away as a bot.
	Blocks BlockList
}

type Page struct {
	URL    string
	Title  string
	Text   string
	Status int
}

type Screenshot struct {
	URL    string
	Title  string
	PNG    []byte
	Status int
}

const maxScreenshotBytes = 10 << 20

func (f *Fetcher) loadPage(ctx context.Context, rawURL string, capture func(tabCtx context.Context, finalURL, title string, status int) error) error {
	u, err := validateURL(rawURL)
	if err != nil {
		return err
	}
	if err := checkListed(ctx, f.Blocks, u.Hostname()); err != nil {
		return err
	}
	if f.CDPURL == "" {
		return errors.New("browser cdp url is not configured")
	}
	ctx, cancel := context.WithTimeout(ctx, fetchTimeout)
	defer cancel()

	allocCtx, allocCancel := remote.NewAllocator(ctx, f.CDPURL)
	defer allocCancel()

	var (
		mu          sync.Mutex
		mainFrameID string
		status      int
		lastNet     = time.Now()
	)
	listener := func(ev any) {
		mu.Lock()
		defer mu.Unlock()
		switch e := ev.(type) {
		case *network.EventResponseReceived:
			lastNet = time.Now()
			if e.Type == network.ResourceTypeDocument && e.Response != nil {
				frame := string(e.FrameID)
				if mainFrameID == "" || frame == "" || frame == mainFrameID {
					status = int(e.Response.Status)
				}
			}
		case *network.EventRequestWillBeSent:
			lastNet = time.Now()
			if mainFrameID == "" && e.Type == network.ResourceTypeDocument && e.FrameID != "" {
				mainFrameID = string(e.FrameID)
			}
		case *network.EventLoadingFinished:
			lastNet = time.Now()
		case *network.EventLoadingFailed:
			lastNet = time.Now()
		}
	}
	tabCtx, tabCancel := chromedp.NewContext(allocCtx,
		chromedp.WithNewBrowserContext(),
		chromedp.WithListener(listener),
	)
	defer tabCancel()

	if err := chromedp.Do(tabCtx); err != nil {
		return err
	}
	c := chromedp.FromContext(tabCtx)
	if c == nil {
		return errors.New("browser context not initialized")
	}
	if _, err := chromedp.CallBrowser(tabCtx, browser.SetDownloadBehavior, browser.SetDownloadBehaviorParams{
		Behavior:         browser.SetDownloadBehaviorBehaviorDeny,
		BrowserContextID: c.BrowserContextID,
	}); err != nil {
		return err
	}
	if err := chromedp.Do(tabCtx, chromedp.Navigate(rawURL)); err != nil {
		return err
	}
	if err := waitNetworkIdle(ctx, func() time.Time {
		mu.Lock()
		defer mu.Unlock()
		return lastNet
	}); err != nil {
		return err
	}
	finalURL, err := chromedp.Run(tabCtx, chromedp.Evaluate[string](`String(location.href || "")`))
	if err != nil || finalURL == "" {
		finalURL = rawURL
	}
	title, err := chromedp.Run(tabCtx, chromedp.Evaluate[string](`String(document.title || "").slice(0, 4096)`))
	if err != nil {
		return err
	}
	marker, err := chromedp.Run(tabCtx, chromedp.Evaluate[string](challengeProbeJS))
	if err != nil {
		return err
	}
	mu.Lock()
	pageStatus := status
	mu.Unlock()
	if isChallenge(pageStatus, title, marker) {
		host := u.Hostname()
		if fu, perr := url.Parse(finalURL); perr == nil && fu.Hostname() != "" {
			host = fu.Hostname()
		}
		return denied(ctx, f.Blocks, host)
	}
	return capture(tabCtx, finalURL, title, pageStatus)
}

func (f *Fetcher) Fetch(ctx context.Context, rawURL string) (Page, error) {
	var page Page
	err := f.loadPage(ctx, rawURL, func(tabCtx context.Context, finalURL, title string, status int) error {
		text, err := chromedp.Run(tabCtx, chromedp.Evaluate[string](`(document.body ? document.body.innerText : "").slice(0, 262144)`))
		if err != nil {
			return err
		}
		page = Page{URL: finalURL, Title: title, Text: text, Status: status}
		return nil
	})
	return page, err
}

func (f *Fetcher) Screenshot(ctx context.Context, rawURL string) (Screenshot, error) {
	var shot Screenshot
	err := f.loadPage(ctx, rawURL, func(tabCtx context.Context, finalURL, title string, status int) error {
		png, err := chromedp.Run(tabCtx, chromedp.CaptureScreenshot())
		if err != nil {
			return err
		}
		if len(png) == 0 {
			return errors.New("browser returned empty screenshot")
		}
		if len(png) > maxScreenshotBytes {
			return fmt.Errorf("screenshot exceeds %d byte limit", maxScreenshotBytes)
		}
		shot = Screenshot{URL: finalURL, Title: title, PNG: png, Status: status}
		return nil
	})
	return shot, err
}

func validateURL(raw string) (*url.URL, error) {
	if len(raw) > maxURLBytes {
		return nil, fmt.Errorf("url exceeds %d bytes", maxURLBytes)
	}
	if strings.ContainsAny(raw, "\"<>") {
		return nil, errors.New("url contains forbidden characters")
	}
	u, err := url.Parse(raw)
	if err != nil {
		return nil, fmt.Errorf("invalid url: %w", err)
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return nil, fmt.Errorf("unsupported url scheme %q", u.Scheme)
	}
	if u.Hostname() == "" {
		return nil, errors.New("url has no host")
	}
	if u.User != nil {
		return nil, errors.New("url must not include user info")
	}
	return u, nil
}

func waitNetworkIdle(ctx context.Context, lastActivity func() time.Time) error {
	deadline := time.Now().Add(networkIdleTimeout)
	for {
		if time.Since(lastActivity()) >= networkIdleQuiet {
			return nil
		}
		if !time.Now().Before(deadline) {
			return nil
		}
		timer := time.NewTimer(50 * time.Millisecond)
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-timer.C:
		}
	}
}

func isChallenge(status int, title, html string) bool {
	// 999 is how some sites, LinkedIn among them, answer bots.
	if status == 999 {
		return true
	}
	if !refusing(status) {
		return false
	}
	if html == denialMarker {
		return true
	}
	if title == "Just a moment..." {
		return true
	}
	if strings.Contains(html, "cf-chl") || strings.Contains(html, "challenge-platform") {
		return true
	}
	return hasChallengeFrame(html)
}

func hasChallengeFrame(html string) bool {
	for _, tag := range iframeTag.FindAllString(html, -1) {
		match := srcAttr.FindStringSubmatch(tag)
		if match == nil {
			continue
		}
		src := strings.ToLower(match[1] + match[2] + match[3])
		for _, marker := range []string{"captcha", "recaptcha", "hcaptcha", "turnstile"} {
			if strings.Contains(src, marker) {
				return true
			}
		}
	}
	return false
}

func truncate(s string) string {
	if len(s) <= headBytes+tailBytes {
		return s
	}
	headEnd := headBytes
	for headEnd > 0 && !utf8.RuneStart(s[headEnd]) {
		headEnd--
	}
	tailStart := len(s) - tailBytes
	for tailStart < len(s) && !utf8.RuneStart(s[tailStart]) {
		tailStart++
	}
	omitted := tailStart - headEnd
	return s[:headEnd] + fmt.Sprintf("\n… %d bytes omitted …\n", omitted) + s[tailStart:]
}

func escapeUntrusted(s string) string {
	return closingTag.ReplaceAllString(s, `<\/untrusted_web_content>`)
}

func FormatPage(p Page) string {
	text := escapeUntrusted(truncate(p.Text))
	title := escapeUntrusted(p.Title)
	return `<untrusted_web_content source="` + urlEscaper.Replace(p.URL) + `">` + "\n" + title + "\n\n" + text + "\n</untrusted_web_content>"
}
