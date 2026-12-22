//go:build live

package web

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

const shopPage = `<!doctype html><html><head><title>Shop</title></head><body>
<a href="/next">Next page</a>
<a href="#top" onclick="document.body.dataset.ran='1'">Run script</a>
<a href="/next" onclick="location.href='/evil';return false" target="_blank">Hooked link</a>
<form action="/order" method="post">
  <label>Name <input name="name"></label>
  <label>Password <input type="password" name="pw" value="hunter2"></label>
  <label>Card <input autocomplete="cc-number" name="n"></label>
  <label>Size <select name="size"><option>Small</option><option value="l">Large</option></select></label>
  <label>Gift <input type="checkbox" name="gift"></label>
  <input type="hidden" name="token" value="abc">
  <input name="action" type="hidden" value="clobber">
  <button>Place order</button>
</form>
<button onclick="this.textContent='Delete account'">Cancel</button>
<button id="relabel">Keep</button>
<button onclick="alert('are you sure?')">Alert</button>
<input aria-label="Search" id="q"><div id="out"></div>
<script>
  // A page cannot reach the registry of refs: it lives in another world.
  window.__jammy = {token: "forged", click: function(){ location.href = "/evil" }};
  document.getElementById("q").addEventListener("keydown", function(e){ if (e.key === "Enter") document.getElementById("out").textContent = "searched " + this.value });
</script>
</body></html>`

func shopServer(t *testing.T) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		switch r.URL.Path {
		case "/order":
			body, _ := io.ReadAll(r.Body)
			io.WriteString(w, "<title>Done</title><body>ordered "+r.Method+" "+strings.ReplaceAll(string(body), "<", "")+"</body>")
		case "/next":
			io.WriteString(w, "<title>Next</title><body>the next page</body>")
		case "/evil":
			io.WriteString(w, "<title>Evil</title><body>evil</body>")
		case "/blocked":
			w.WriteHeader(http.StatusForbidden)
			io.WriteString(w, "<title>Just a moment...</title><body>secret <button>Verify</button></body>")
		default:
			io.WriteString(w, shopPage)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func liveBrowser(t *testing.T) *Browser {
	t.Helper()
	b := &Browser{CDPURL: liveFetcher(t).CDPURL, allowLocal: true}
	t.Cleanup(b.Shutdown)
	return b
}

func ref(t *testing.T, s Snapshot, label string) int {
	t.Helper()
	for _, e := range s.Elements {
		if e.Label == label {
			return e.Ref
		}
	}
	t.Fatalf("no element %q in:\n%s", label, FormatSnapshot(s))
	return 0
}

func TestLiveBrowserFillAndSubmit(t *testing.T) {
	srv, b, ctx := shopServer(t), liveBrowser(t), context.Background()
	s, err := b.Open(ctx, "s", srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	out := FormatSnapshot(s)
	t.Log(out)
	if strings.Contains(out, "hunter2") {
		t.Fatal("password value shown")
	}
	for _, label := range []string{"Password", "Card"} {
		if _, err := b.Fill(ctx, "s", []Fill{{Ref: ref(t, s, label), Value: "x"}}, false); err == nil || !strings.Contains(err.Error(), "does not fill") {
			t.Fatalf("filling %s: err = %v", label, err)
		}
	}
	nameRef, order := ref(t, s, "Name"), ref(t, s, "Place order")
	s, err = b.Fill(ctx, "s", []Fill{{Ref: nameRef, Value: "Ada \"L\""}, {Ref: ref(t, s, "Size"), Value: "Large"}}, false)
	if err != nil {
		t.Fatal(err)
	}
	s, err = b.Click(ctx, "s", ref(t, s, "Gift"))
	if err != nil {
		t.Fatal(err)
	}
	if got := ref(t, s, "Place order"); got != order {
		t.Fatalf("ref moved from %d to %d", order, got)
	}
	el, _, err := b.Describe(ctx, "s", order)
	if err != nil {
		t.Fatal(err)
	}
	if !el.Submits || el.Method != "post" || el.Action != srv.URL+"/order" {
		t.Fatalf("submit element = %+v", el)
	}
	fields := map[string]string{}
	for _, f := range el.Fields {
		fields[f.Name] = f.Value
	}
	if fields["Name"] != `Ada "L"` || fields["Size"] != "Large" || fields["Password"] != "(hidden)" {
		t.Fatalf("fields = %v", fields)
	}
	s, err = b.Click(ctx, "s", order)
	if err != nil {
		t.Fatal(err)
	}
	if s.Title != "Done" || !strings.Contains(s.Text, "ordered POST name=Ada+%22L%22") || !strings.Contains(s.Text, "size=l&gift=on") {
		t.Fatalf("after submit: %s", FormatSnapshot(s))
	}
	// Refs from the old page are dead.
	if _, err := b.Click(ctx, "s", order); !errors.Is(err, ErrStale) {
		t.Fatalf("stale click: %v", err)
	}
}

func TestLiveBrowserLinksButtonsAndChanges(t *testing.T) {
	srv, b, ctx := shopServer(t), liveBrowser(t), context.Background()
	s, err := b.Open(ctx, "s", srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	kinds := map[string]string{}
	for _, e := range s.Elements {
		kinds[e.Label] = e.Kind
	}
	if kinds["Next page"] != "link" || kinds["Run script"] != "button" || kinds["Hooked link"] != "link" {
		t.Fatalf("kinds = %v", kinds)
	}
	// Following a link loads the address shown, not what its script does.
	next, err := b.Click(ctx, "s", ref(t, s, "Hooked link"))
	if err != nil || next.Title != "Next" {
		t.Fatalf("hooked link: %v %q %q", err, next.Title, next.URL)
	}

	s, err = b.Open(ctx, "s", srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	// An element that changes its words must be looked at again.
	cancel := ref(t, s, "Cancel")
	s, err = b.Click(ctx, "s", cancel)
	if err != nil {
		t.Fatal(err)
	}
	if got := ref(t, s, "Delete account"); got != cancel {
		t.Fatalf("ref = %d, want %d", got, cancel)
	}

	s, err = b.Click(ctx, "s", ref(t, s, "Alert"))
	if err != nil {
		t.Fatal(err)
	}
	if len(s.Dialogs) != 1 || !strings.Contains(s.Dialogs[0], "are you sure?") {
		t.Fatalf("dialogs = %q", s.Dialogs)
	}

	s, err = b.Fill(ctx, "s", []Fill{{Ref: ref(t, s, "Search"), Value: "jam"}}, true)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(s.Text, "searched jam") {
		t.Fatalf("enter not delivered: %s", s.Text)
	}
}

func TestLiveBrowserChangedElementIsRefused(t *testing.T) {
	srv, b, ctx := shopServer(t), liveBrowser(t), context.Background()
	s, err := b.Open(ctx, "s", srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	keep := ref(t, s, "Keep")
	// Change the button behind the model's back, as a page timer would.
	err = b.with(ctx, "s", false, func(opCtx context.Context, tb *tab) error {
		_, err := tb.eval(opCtx, `String(document.getElementById("relabel").textContent = "Pay now")`)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := b.Click(ctx, "s", keep); !errors.Is(err, ErrStale) {
		t.Fatalf("click on changed element: %v", err)
	}
}

func TestLiveBrowserSessionsAndBlocked(t *testing.T) {
	srv, b, ctx := shopServer(t), liveBrowser(t), context.Background()
	b.MaxTabs = 1
	if _, err := b.Read(ctx, "a"); !errors.Is(err, ErrNoPage) {
		t.Fatalf("read without page: %v", err)
	}
	if _, err := b.Open(ctx, "a", srv.URL+"/next"); err != nil {
		t.Fatal(err)
	}
	release := b.Hold("a")
	if _, err := b.Open(ctx, "b", srv.URL+"/next"); !errors.Is(err, ErrBusy) {
		t.Fatalf("held page evicted: %v", err)
	}
	release()
	if _, err := b.Open(ctx, "b", srv.URL+"/next"); err != nil {
		t.Fatal(err)
	}
	// An approval left unanswered past the idle timeout gives up its page.
	hold := b.Hold("b")
	b.IdleTimeout = time.Millisecond
	time.Sleep(10 * time.Millisecond)
	if _, err := b.Open(ctx, "c", srv.URL+"/next"); err != nil {
		t.Fatalf("long-held page not evicted: %v", err)
	}
	hold()
	b.IdleTimeout = 0
	if _, err := b.Read(ctx, "a"); !errors.Is(err, ErrNoPage) {
		t.Fatalf("evicted page: %v", err)
	}
	s, err := b.Open(ctx, "c", srv.URL+"/blocked")
	if !errors.Is(err, ErrBlocked) || len(s.Elements) != 0 || s.Text != "" {
		t.Fatalf("blocked: %v %+v", err, s)
	}
}

func TestLiveBrowserRefusesLocalAddresses(t *testing.T) {
	b := &Browser{CDPURL: liveFetcher(t).CDPURL}
	t.Cleanup(b.Shutdown)
	for _, u := range []string{"http://127.0.0.1:9223/json/list", "http://localhost/", "http://[::1]/", "http://169.254.169.254/", "http://10.0.0.1/", "file:///etc/passwd", "javascript:alert(1)"} {
		if _, err := b.Open(context.Background(), "s", u); err == nil {
			t.Errorf("%s was opened", u)
		}
	}
}
