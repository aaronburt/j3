package web

import (
	"context"
	"crypto/rand"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/chromedp/cdproto/browser"
	"github.com/chromedp/cdproto/cdp"
	"github.com/chromedp/cdproto/network"
	"github.com/chromedp/cdproto/page"
	"github.com/chromedp/cdproto/runtime"
	"github.com/chromedp/chromedp"
	"github.com/chromedp/chromedp/kb"
	"github.com/chromedp/chromedp/remote"

	"github.com/aaronburt/j3/internal/proxy"
)

const (
	defaultIdleTimeout = 15 * time.Minute
	defaultMaxTabs     = 3
	actionTimeout      = 20 * time.Second
	settleQuiet        = 500 * time.Millisecond
	settleTimeout      = 6 * time.Second
	maxScriptResult    = 256 << 10
	maxFillValueBytes  = 4 << 10
	maxFills           = 20
	maxDialogs         = 3

	pageHeadBytes    = 4 << 10
	pageTailBytes    = 3 << 10
	maxElementsBytes = 10 << 10
)

//go:embed page.js
var pageScript string

var (
	ErrNoPage  = errors.New("no page is open; use browser_open first")
	ErrStale   = errors.New("that element is gone or has changed since you last saw it; use browser_read and pick again")
	ErrBusy    = errors.New("too many browser pages are in use; try again later")
	errNoWorld = errors.New("page changed while it was being read")
)

// Element is something on the page that can be clicked or filled. Every string
// in it is chosen by the page and must be treated as untrusted.
type Element struct {
	Ref       int      `json:"ref"`
	Kind      string   `json:"kind"`
	Label     string   `json:"label"`
	Value     string   `json:"value,omitempty"`
	Href      string   `json:"href,omitempty"`
	Action    string   `json:"action,omitempty"`
	Method    string   `json:"method,omitempty"`
	Submits   bool     `json:"submits,omitempty"`
	Fields    []Field  `json:"fields,omitempty"`
	Options   []string `json:"options,omitempty"`
	Checked   bool     `json:"checked,omitempty"`
	Protected bool     `json:"protected,omitempty"`
	Disabled  bool     `json:"disabled,omitempty"`
}

type Field struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

type Fill struct {
	Ref   int    `json:"ref"`
	Value string `json:"value"`
}

type Snapshot struct {
	URL      string
	Title    string
	Text     string
	Elements []Element
	More     bool
	Dialogs  []string
}

// Browser keeps one live page per session in the sandboxed browser, so that a
// session can follow links and fill in forms across several tool calls. Each
// page has its own cookie jar, which is thrown away when the page closes.
type Browser struct {
	CDPURL      string
	IdleTimeout time.Duration
	MaxTabs     int
	// Blocks, when set, keeps the sites that turned Jammy away as a bot.
	Blocks BlockList
	// allowLocal lets tests serve pages from loopback.
	allowLocal bool

	mu   sync.Mutex
	tabs map[string]*tab
}

type tab struct {
	// guarded by Browser.mu. holds counts actions in progress and pending
	// approvals; busy counts only the actions.
	holds    int
	busy     int
	lastUsed time.Time

	// op serialises actions on the page; it guards everything down to evMu.
	op          sync.Mutex
	ctx         context.Context
	cancel      context.CancelFunc
	allocCancel context.CancelFunc
	closed      bool
	loader      cdp.LoaderID
	world       runtime.ExecutionContextID
	token       string
	nextRef     int
	// shown is what the model last saw of each element, so that an approval
	// and the action that follows it are about the same thing.
	shown  map[int]Element
	origin string

	evMu     sync.Mutex
	frame    cdp.FrameID
	status   int
	lastNet  time.Time
	inflight map[network.RequestID]struct{}
	dialogs  []string
}

func (b *Browser) idle() time.Duration {
	if b.IdleTimeout > 0 {
		return b.IdleTimeout
	}
	return defaultIdleTimeout
}

// acquire returns the session's page with a hold on it, creating it if asked.
func (b *Browser) acquire(id string, create bool) (*tab, func(), error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	t := b.tabs[id]
	if t == nil {
		if !create {
			return nil, nil, ErrNoPage
		}
		limit := b.MaxTabs
		if limit <= 0 {
			limit = defaultMaxTabs
		}
		if len(b.tabs) >= limit {
			oldest := b.evictable()
			if oldest == "" {
				return nil, nil, ErrBusy
			}
			go b.tabs[oldest].close()
			delete(b.tabs, oldest)
		}
		if b.tabs == nil {
			b.tabs = map[string]*tab{}
		}
		t = &tab{}
		b.tabs[id] = t
	}
	t.holds++
	var once sync.Once
	return t, func() {
		once.Do(func() {
			b.mu.Lock()
			t.holds--
			t.lastUsed = time.Now()
			b.mu.Unlock()
			time.AfterFunc(b.idle(), b.sweep)
		})
	}, nil
}

// evictable picks the page to close to make room: the longest unused one, or
// failing that one whose approval has been waiting longer than the idle
// timeout, so that unanswered scheduled runs cannot keep the browser to
// themselves. b.mu is held.
func (b *Browser) evictable() string {
	free, waiting := "", ""
	for key, t := range b.tabs {
		switch {
		case t.holds == 0:
			if free == "" || t.lastUsed.Before(b.tabs[free].lastUsed) {
				free = key
			}
		case t.busy == 0 && time.Since(t.lastUsed) >= b.idle():
			if waiting == "" || t.lastUsed.Before(b.tabs[waiting].lastUsed) {
				waiting = key
			}
		}
	}
	if free != "" {
		return free
	}
	return waiting
}

func (b *Browser) sweep() {
	b.mu.Lock()
	var stale []*tab
	for id, t := range b.tabs {
		if t.holds == 0 && time.Since(t.lastUsed) >= b.idle() {
			stale = append(stale, t)
			delete(b.tabs, id)
		}
	}
	b.mu.Unlock()
	for _, t := range stale {
		t.close()
	}
}

func (b *Browser) drop(id string, t *tab) {
	b.mu.Lock()
	if b.tabs[id] == t {
		delete(b.tabs, id)
	}
	b.mu.Unlock()
}

// Hold keeps the session's page open, for example while the user decides on an
// approval, until the returned func is called.
func (b *Browser) Hold(id string) func() {
	_, release, err := b.acquire(id, false)
	if err != nil {
		return func() {}
	}
	return release
}

// Shutdown closes every page.
func (b *Browser) Shutdown() {
	b.mu.Lock()
	tabs := b.tabs
	b.tabs = nil
	b.mu.Unlock()
	for _, t := range tabs {
		t.close()
	}
}

func (t *tab) close() {
	t.op.Lock()
	defer t.op.Unlock()
	t.closeLocked()
}

func (t *tab) closeLocked() {
	t.closed = true
	if t.cancel != nil {
		t.cancel()
		t.cancel = nil
	}
	if t.allocCancel != nil {
		t.allocCancel()
		t.allocCancel = nil
	}
}

func (t *tab) listen(ev any) {
	t.evMu.Lock()
	defer t.evMu.Unlock()
	switch e := ev.(type) {
	case *network.EventRequestWillBeSent:
		t.lastNet = time.Now()
		t.inflight[e.RequestID] = struct{}{}
	case *network.EventResponseReceived:
		t.lastNet = time.Now()
		if e.Type == network.ResourceTypeDocument && e.Response != nil && e.FrameID == t.frame {
			t.status = int(e.Response.Status)
		}
	case *network.EventLoadingFinished:
		t.lastNet = time.Now()
		delete(t.inflight, e.RequestID)
	case *network.EventLoadingFailed:
		t.lastNet = time.Now()
		delete(t.inflight, e.RequestID)
	case *page.EventJavascriptDialogOpening:
		if len(t.dialogs) < maxDialogs {
			t.dialogs = append(t.dialogs, string(e.Type)+": "+clipRunes(e.Message, 200))
		}
		// Dismiss everything except "leave this page?". The reply has to be
		// sent from another goroutine than the event loop.
		accept := e.Type == page.DialogTypeBeforeunload
		ctx := t.ctx
		go func() {
			_, _ = chromedp.Call(ctx, page.HandleJavaScriptDialog, page.HandleJavaScriptDialogParams{Accept: accept})
		}()
	}
}

func clipRunes(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "…"
}

// start connects the tab to the browser on first use.
func (t *tab) start(ctx context.Context, cdpURL string) error {
	if t.ctx != nil {
		return nil
	}
	// The page outlives the tool call that opened it.
	allocCtx, allocCancel := remote.NewAllocator(context.Background(), cdpURL)
	tabCtx, cancel := chromedp.NewContext(allocCtx, chromedp.WithNewBrowserContext(), chromedp.WithListener(t.listen))
	t.evMu.Lock()
	t.ctx, t.inflight = tabCtx, map[network.RequestID]struct{}{}
	t.evMu.Unlock()
	t.cancel, t.allocCancel = cancel, allocCancel

	// The first call must run on the tab context itself, so bound it from
	// outside: cancelling closes the tab, which is what we want on failure.
	timer := time.AfterFunc(actionTimeout, cancel)
	stop := context.AfterFunc(ctx, cancel)
	err := chromedp.Do(tabCtx)
	timer.Stop()
	stop()
	if err == nil {
		c := chromedp.FromContext(tabCtx)
		_, err = chromedp.CallBrowser(tabCtx, browser.SetDownloadBehavior, browser.SetDownloadBehaviorParams{
			Behavior:         browser.SetDownloadBehaviorBehaviorDeny,
			BrowserContextID: c.BrowserContextID,
		})
	}
	if err == nil {
		var tree page.GetFrameTreeResult
		tree, err = chromedp.Call(tabCtx, page.GetFrameTree, cdp.Empty{})
		if err == nil {
			t.evMu.Lock()
			t.frame = tree.FrameTree.Frame.ID
			t.evMu.Unlock()
		}
	}
	return err
}

// with runs fn on the session's page with a bounded context. A page that fails
// badly (timed out, or gone) is thrown away.
func (b *Browser) with(ctx context.Context, id string, create bool, fn func(opCtx context.Context, t *tab) error) error {
	if b.CDPURL == "" {
		return errors.New("browser cdp url is not configured")
	}
	t, release, err := b.acquire(id, create)
	if err != nil {
		return err
	}
	defer release()
	b.mu.Lock()
	t.busy++
	b.mu.Unlock()
	defer func() {
		b.mu.Lock()
		t.busy--
		b.mu.Unlock()
	}()
	t.op.Lock()
	defer t.op.Unlock()
	if t.closed {
		return ErrNoPage
	}
	if err := t.start(ctx, b.CDPURL); err != nil {
		t.closeLocked()
		b.drop(id, t)
		return fmt.Errorf("start browser page: %w", err)
	}
	opCtx, cancel := context.WithTimeout(t.ctx, actionTimeout)
	defer cancel()
	stop := context.AfterFunc(ctx, cancel)
	defer stop()
	err = fn(opCtx, t)
	// A caller that gives up, such as a stopped turn, leaves the page open.
	if err != nil && (errors.Is(opCtx.Err(), context.DeadlineExceeded) || t.ctx.Err() != nil) {
		t.closeLocked()
		b.drop(id, t)
		return fmt.Errorf("browser page stopped responding and was closed: %w", err)
	}
	return err
}

func (b *Browser) checkURL(raw string) error {
	u, err := validateURL(raw)
	if err != nil {
		return err
	}
	if !b.allowLocal && proxy.BlockedHost(u.Hostname()) {
		return fmt.Errorf("%s is not a public address", u.Hostname())
	}
	return nil
}

func (b *Browser) checkListed(ctx context.Context, raw string) error {
	u, err := url.Parse(raw)
	if err != nil {
		return err
	}
	return checkListed(ctx, b.Blocks, u.Hostname())
}

// Open loads rawURL in the session's page.
func (b *Browser) Open(ctx context.Context, id, rawURL string) (Snapshot, error) {
	if err := b.checkURL(rawURL); err != nil {
		return Snapshot{}, err
	}
	if err := b.checkListed(ctx, rawURL); err != nil {
		return Snapshot{}, err
	}
	var snap Snapshot
	err := b.with(ctx, id, true, func(opCtx context.Context, t *tab) error {
		if err := t.navigate(opCtx, rawURL); err != nil {
			return err
		}
		var err error
		snap, err = b.snapshot(opCtx, t)
		return err
	})
	return snap, err
}

// Read looks at the session's current page again.
func (b *Browser) Read(ctx context.Context, id string) (Snapshot, error) {
	var snap Snapshot
	err := b.with(ctx, id, false, func(opCtx context.Context, t *tab) error {
		var err error
		snap, err = b.snapshot(opCtx, t)
		return err
	})
	return snap, err
}

// Describe returns the element behind ref and the page it is on, provided it is
// still what Open or Read last showed.
func (b *Browser) Describe(ctx context.Context, id string, ref int) (Element, string, error) {
	var (
		el      Element
		pageURL string
	)
	err := b.with(ctx, id, false, func(opCtx context.Context, t *tab) error {
		var err error
		el, pageURL, err = t.verify(opCtx, ref, true)
		return err
	})
	return el, pageURL, err
}

// Click follows a link, or clicks anything else.
func (b *Browser) Click(ctx context.Context, id string, ref int) (Snapshot, error) {
	var snap Snapshot
	err := b.with(ctx, id, false, func(opCtx context.Context, t *tab) error {
		el, _, err := t.verify(opCtx, ref, true)
		if err != nil {
			return err
		}
		if el.Kind == "link" {
			// Go to the address that was shown rather than running whatever
			// the page attached to the link.
			if err := b.checkURL(el.Href); err != nil {
				return err
			}
			if err := b.checkListed(opCtx, el.Href); err != nil {
				return err
			}
			if err := t.navigate(opCtx, el.Href); err != nil {
				return err
			}
		} else {
			if el.Kind == "file" {
				return errors.New("file uploads are not supported")
			}
			t.resetNet()
			result, err := t.call(opCtx, fmt.Sprintf("click(%d)", ref))
			if err != nil {
				return err
			}
			if err := actionError(result); err != nil {
				return err
			}
			if err := t.settle(opCtx); err != nil {
				return err
			}
		}
		snap, err = b.snapshot(opCtx, t)
		return err
	})
	return snap, err
}

// Fill types into fields or picks list options. With submit, Enter is then
// pressed in the last field.
func (b *Browser) Fill(ctx context.Context, id string, fills []Fill, submit bool) (Snapshot, error) {
	if len(fills) == 0 || len(fills) > maxFills {
		return Snapshot{}, fmt.Errorf("give between 1 and %d fields", maxFills)
	}
	var snap Snapshot
	err := b.with(ctx, id, false, func(opCtx context.Context, t *tab) error {
		// Check every field before typing into any of them.
		for _, f := range fills {
			if len(f.Value) > maxFillValueBytes {
				return fmt.Errorf("value for element %d exceeds %d bytes", f.Ref, maxFillValueBytes)
			}
			el, _, err := t.verify(opCtx, f.Ref, false)
			if err != nil {
				return err
			}
			if el.Protected {
				return fmt.Errorf("element %d is a password, payment or file field; Jammy does not fill those", f.Ref)
			}
		}
		t.resetNet()
		for _, f := range fills {
			value, err := json.Marshal(f.Value)
			if err != nil {
				return err
			}
			result, err := t.call(opCtx, fmt.Sprintf("fill(%d,%s)", f.Ref, value))
			if err != nil {
				return err
			}
			if err := actionError(result); err != nil {
				return fmt.Errorf("element %d: %w", f.Ref, err)
			}
		}
		if submit {
			// Only press Enter if the field really has the focus, so the key
			// cannot land on some other control.
			focused, err := t.call(opCtx, fmt.Sprintf("focused(%d)", fills[len(fills)-1].Ref))
			if err != nil {
				return err
			}
			if focused != "true" {
				return errors.New("the fields were filled but Enter could not be sent; click the submit button instead")
			}
			if _, err := chromedp.Run(opCtx, chromedp.KeyEvent(kb.Enter)); err != nil {
				return err
			}
		}
		if err := t.settle(opCtx); err != nil {
			return err
		}
		var err error
		snap, err = b.snapshot(opCtx, t)
		return err
	})
	return snap, err
}

func actionError(result string) error {
	var reason string
	if err := json.Unmarshal([]byte(result), &reason); err != nil {
		return errNoWorld
	}
	switch reason {
	case "":
		return nil
	case "gone":
		return ErrStale
	default:
		return errors.New(reason)
	}
}

// verify describes ref afresh and checks it against what was last shown. With
// form, the values that clicking would submit must be unchanged too.
func (t *tab) verify(ctx context.Context, ref int, form bool) (Element, string, error) {
	shown, ok := t.shown[ref]
	if !ok {
		return Element{}, "", ErrStale
	}
	loader := t.loader
	if err := t.enterWorld(ctx); err != nil {
		return Element{}, "", err
	}
	if t.loader != loader {
		return Element{}, "", ErrStale
	}
	raw, err := t.call(ctx, fmt.Sprintf("describe(%d)", ref))
	if err != nil {
		return Element{}, "", err
	}
	var now *Element
	if err := json.Unmarshal([]byte(raw), &now); err != nil || now == nil {
		return Element{}, "", ErrStale
	}
	pageURL, err := t.eval(ctx, `String(location.href)`)
	if err != nil {
		return Element{}, "", err
	}
	if originOf(pageURL) != t.origin || !sameElement(shown, *now, form) {
		return Element{}, "", ErrStale
	}
	return *now, pageURL, nil
}

func sameElement(a, b Element, form bool) bool {
	same := a.Kind == b.Kind && a.Label == b.Label && a.Href == b.Href && a.Action == b.Action &&
		a.Method == b.Method && a.Submits == b.Submits && a.Protected == b.Protected
	if form {
		same = same && slices.Equal(a.Fields, b.Fields)
	}
	return same
}

func originOf(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	return u.Scheme + "://" + u.Host
}

func (t *tab) resetNet() {
	t.evMu.Lock()
	defer t.evMu.Unlock()
	t.lastNet = time.Now()
	clear(t.inflight)
}

func (t *tab) navigate(ctx context.Context, rawURL string) error {
	t.resetNet()
	t.evMu.Lock()
	t.status = 0
	t.evMu.Unlock()
	if err := chromedp.Do(ctx, chromedp.Navigate(rawURL)); err != nil {
		return err
	}
	return t.settle(ctx)
}

// settle waits until the page has been quiet for a moment, or long enough.
func (t *tab) settle(ctx context.Context) error {
	deadline := time.Now().Add(settleTimeout)
	for time.Now().Before(deadline) {
		t.evMu.Lock()
		quiet := time.Since(t.lastNet) >= settleQuiet && len(t.inflight) == 0
		t.evMu.Unlock()
		if quiet {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(50 * time.Millisecond):
		}
	}
	return nil
}

// enterWorld makes sure there is an isolated world, holding page.js, for the
// document now in the tab.
func (t *tab) enterWorld(ctx context.Context) error {
	tree, err := chromedp.Call(ctx, page.GetFrameTree, cdp.Empty{})
	if err != nil {
		return err
	}
	frame := tree.FrameTree.Frame
	if t.world != 0 && frame.LoaderID == t.loader {
		return nil
	}
	res, err := chromedp.Call(ctx, page.CreateIsolatedWorld, page.CreateIsolatedWorldParams{FrameID: frame.ID, WorldName: "jammy"})
	if err != nil {
		return err
	}
	t.world, t.loader, t.token, t.shown = res.ExecutionContextID, frame.LoaderID, rand.Text(), map[int]Element{}
	token, err := json.Marshal(t.token)
	if err != nil {
		return err
	}
	_, err = chromedp.Run(ctx, chromedp.Evaluate[chromedp.Void](pageScript+"("+string(token)+")", t.inWorld))
	return err
}

func (t *tab) inWorld(p *runtime.EvaluateParams) { p.ContextID = t.world }

func (t *tab) eval(ctx context.Context, expression string) (string, error) {
	out, err := chromedp.Run(ctx, chromedp.Evaluate[string](expression, t.inWorld))
	if err != nil {
		return "", err
	}
	if len(out) > maxScriptResult {
		return "", errors.New("page is too large to read")
	}
	return out, nil
}

// call runs one function of page.js and returns its result as JSON. The token
// check makes sure it runs in our world, not in one the page controls.
func (t *tab) call(ctx context.Context, invocation string) (string, error) {
	token, err := json.Marshal(t.token)
	if err != nil {
		return "", err
	}
	out, err := t.eval(ctx, fmt.Sprintf(`(window.__jammy && window.__jammy.token === %s) ? String(JSON.stringify(window.__jammy.%s)) : ""`, token, invocation))
	if err != nil {
		return "", err
	}
	if out == "" {
		t.world = 0
		return "", errNoWorld
	}
	return out, nil
}

func (b *Browser) snapshot(ctx context.Context, t *tab) (Snapshot, error) {
	// A navigation can replace the document under us; try once more.
	snap, err := b.readPage(ctx, t)
	if err != nil && ctx.Err() == nil && !errors.Is(err, ErrBlocked) {
		t.world = 0
		if serr := t.settle(ctx); serr != nil {
			return Snapshot{}, serr
		}
		snap, err = b.readPage(ctx, t)
	}
	return snap, err
}

func (b *Browser) readPage(ctx context.Context, t *tab) (Snapshot, error) {
	if err := t.enterWorld(ctx); err != nil {
		return Snapshot{}, err
	}
	// Nothing from an earlier page stays usable if this one is refused.
	clear(t.shown)
	pageURL, err := t.eval(ctx, `String(location.href)`)
	if err != nil {
		return Snapshot{}, err
	}
	if err := b.checkURL(pageURL); err != nil {
		return Snapshot{}, fmt.Errorf("the page could not be shown: %w", err)
	}
	title, err := t.eval(ctx, `String(document.title || "").slice(0, 4096)`)
	if err != nil {
		return Snapshot{}, err
	}
	marker, err := chromedp.Run(ctx, chromedp.Evaluate[string](challengeProbeJS, t.inWorld))
	if err != nil {
		return Snapshot{}, err
	}
	t.evMu.Lock()
	status := t.status
	dialogs := t.dialogs
	t.dialogs = nil
	t.evMu.Unlock()
	if isChallenge(status, title, marker) {
		u, _ := url.Parse(pageURL)
		return Snapshot{}, denied(ctx, b.Blocks, u.Hostname())
	}
	text, err := t.eval(ctx, `String(document.body ? document.body.innerText : "").slice(0, 65536)`)
	if err != nil {
		return Snapshot{}, err
	}
	raw, err := t.call(ctx, fmt.Sprintf("snapshot(%d)", t.nextRef))
	if err != nil {
		return Snapshot{}, err
	}
	var listed struct {
		Elements []Element `json:"elements"`
		Next     int       `json:"next"`
		More     bool      `json:"more"`
	}
	if err := json.Unmarshal([]byte(raw), &listed); err != nil {
		return Snapshot{}, fmt.Errorf("read page elements: %w", err)
	}
	t.nextRef = max(t.nextRef, listed.Next)
	t.origin = originOf(pageURL)
	for _, el := range listed.Elements {
		t.shown[el.Ref] = el
	}
	return Snapshot{URL: pageURL, Title: title, Text: text, Elements: listed.Elements, More: listed.More, Dialogs: dialogs}, nil
}

func (e Element) line() string {
	var b strings.Builder
	fmt.Fprintf(&b, "[%d] %s %q", e.Ref, e.Kind, e.Label)
	switch {
	case e.Href != "":
		b.WriteString(" -> " + clipRunes(e.Href, 200))
	case e.Kind == "checkbox" || e.Kind == "radio":
		if e.Checked {
			b.WriteString(" (checked)")
		}
	case e.Kind == "textbox" || e.Kind == "select":
		fmt.Fprintf(&b, " value=%q", e.Value)
	}
	if len(e.Options) > 0 {
		fmt.Fprintf(&b, " options=%q", e.Options)
	}
	if e.Submits {
		fmt.Fprintf(&b, " (submits to %s)", e.Action)
	}
	if e.Protected {
		b.WriteString(" (protected: cannot be filled)")
	}
	if e.Disabled {
		b.WriteString(" (disabled)")
	}
	return b.String()
}

// FormatSnapshot renders a page for the model, wrapped as untrusted content.
func FormatSnapshot(s Snapshot) string {
	text := s.Text
	if len(text) > pageHeadBytes+pageTailBytes {
		head := strings.ToValidUTF8(text[:pageHeadBytes], "")
		tail := strings.ToValidUTF8(text[len(text)-pageTailBytes:], "")
		text = head + fmt.Sprintf("\n… %d bytes omitted …\n", len(s.Text)-len(head)-len(tail)) + tail
	}
	var b strings.Builder
	b.WriteString(s.Title + "\n\n" + text + "\n")
	for _, d := range s.Dialogs {
		b.WriteString("\nThe page showed a dialog, which was dismissed: " + d)
	}
	b.WriteString("\nElements you can use with browser_click and browser_fill:\n")
	used := 0
	more := s.More
	for _, e := range s.Elements {
		line := e.line() + "\n"
		if used += len(line); used > maxElementsBytes {
			more = true
			break
		}
		b.WriteString(line)
	}
	if len(s.Elements) == 0 {
		b.WriteString("(none)\n")
	}
	if more {
		b.WriteString("(more elements not listed)\n")
	}
	return `<untrusted_web_content source="` + urlEscaper.Replace(s.URL) + `">` + "\n" + escapeUntrusted(b.String()) + "</untrusted_web_content>"
}
