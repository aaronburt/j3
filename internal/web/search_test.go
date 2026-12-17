package web

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

func newSearchServer(t *testing.T, h http.HandlerFunc) *Searcher {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	return &Searcher{BaseURL: srv.URL, HTTP: srv.Client()}
}

func TestSearchNormalResults(t *testing.T) {
	var gotQuery url.Values
	var gotRawQuery string
	s := newSearchServer(t, func(w http.ResponseWriter, r *http.Request) {
		gotQuery = r.URL.Query()
		gotRawQuery = r.URL.RawQuery
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		fmt.Fprint(w, `{"results":[
			{"title":"First","url":"https://example.com/a","content":"alpha"},
			{"title":"Second","url":"http://example.org/b","content":"beta"}
		]}`)
	})

	rs, err := s.Search(context.Background(), "  go search test  ", 5)
	if err != nil {
		t.Fatal(err)
	}
	if len(rs) != 2 {
		t.Fatalf("got %d results, want 2", len(rs))
	}
	if rs[0].Title != "First" || rs[0].URL != "https://example.com/a" || rs[0].Snippet != "alpha" {
		t.Fatalf("unexpected first result: %+v", rs[0])
	}
	if rs[1].Title != "Second" || rs[1].URL != "http://example.org/b" || rs[1].Snippet != "beta" {
		t.Fatalf("unexpected second result: %+v", rs[1])
	}
	if gotQuery.Get("q") != "go search test" || gotQuery.Get("format") != "json" {
		t.Fatalf("unexpected query params: %v", gotQuery)
	}
	if len(gotQuery) != 2 {
		t.Fatalf("unexpected extra query params in %q", gotRawQuery)
	}
}

func TestSearchQueryEncoded(t *testing.T) {
	var gotQuery url.Values
	var gotRawQuery string
	s := newSearchServer(t, func(w http.ResponseWriter, r *http.Request) {
		gotQuery = r.URL.Query()
		gotRawQuery = r.URL.RawQuery
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"results":[]}`)
	})

	q := `a b&c=d/é?"#`
	if _, err := s.Search(context.Background(), q, 3); err != nil {
		t.Fatal(err)
	}
	if gotQuery.Get("q") != q {
		t.Fatalf("q = %q, want %q (raw %q)", gotQuery.Get("q"), q, gotRawQuery)
	}
	if gotQuery.Get("format") != "json" {
		t.Fatalf("format = %q", gotQuery.Get("format"))
	}
	if len(gotQuery) != 2 {
		t.Fatalf("unexpected query params: %v (raw %q)", gotQuery, gotRawQuery)
	}
	if strings.Contains(gotRawQuery, "a b") {
		t.Fatalf("query not URL-encoded: %q", gotRawQuery)
	}
}

func TestSearchQueryValidation(t *testing.T) {
	s := &Searcher{BaseURL: "http://127.0.0.1:1"}
	if _, err := s.Search(context.Background(), "   ", 5); err == nil {
		t.Fatal("expected error for empty query")
	}
	if _, err := s.Search(context.Background(), strings.Repeat("x", 301), 5); err == nil {
		t.Fatal("expected error for long query")
	}
	ok := newSearchServer(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"results":[]}`)
	})
	if _, err := ok.Search(context.Background(), strings.Repeat("x", 300), 5); err != nil {
		t.Fatalf("300-rune query should be accepted, got %v", err)
	}
}

func TestSearchCountClamped(t *testing.T) {
	results := make([]string, 0, 12)
	for i := 0; i < 12; i++ {
		results = append(results, fmt.Sprintf(`{"title":"t%d","url":"https://example.com/%d","content":"c"}`, i, i))
	}
	body := `{"results":[` + strings.Join(results, ",") + `]}`
	s := newSearchServer(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, body)
	})

	rs, err := s.Search(context.Background(), "q", 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(rs) != 1 {
		t.Fatalf("count 0 clamped: got %d results, want 1", len(rs))
	}
	rs, err = s.Search(context.Background(), "q", 50)
	if err != nil {
		t.Fatal(err)
	}
	if len(rs) != 10 {
		t.Fatalf("count 50 clamped: got %d results, want 10", len(rs))
	}
}

func TestSearchBodyTooLarge(t *testing.T) {
	s := newSearchServer(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"results":[]}`))
		w.Write([]byte(strings.Repeat(" ", 1<<20)))
	})
	_, err := s.Search(context.Background(), "q", 3)
	if err == nil || err.Error() != "search response too large" {
		t.Fatalf("err = %v, want search response too large", err)
	}
}

func TestSearchMalformedJSON(t *testing.T) {
	s := newSearchServer(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"results": [`)
	})
	if _, err := s.Search(context.Background(), "q", 3); err == nil {
		t.Fatal("expected error for malformed JSON")
	}
}

func TestSearchWrongContentType(t *testing.T) {
	s := newSearchServer(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		fmt.Fprint(w, `{"results":[]}`)
	})
	if _, err := s.Search(context.Background(), "q", 3); err == nil {
		t.Fatal("expected error for wrong content type")
	}
}

func TestSearchStatus500(t *testing.T) {
	s := newSearchServer(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusInternalServerError)
		fmt.Fprint(w, `{"results":[]}`)
	})
	if _, err := s.Search(context.Background(), "q", 3); err == nil {
		t.Fatal("expected error for status 500")
	}
}

func TestSearchRedirectRejected(t *testing.T) {
	var targetHit bool
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		targetHit = true
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"results":[]}`)
	}))
	t.Cleanup(target.Close)

	s := newSearchServer(t, func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.URL+"/search?q=x&format=json", http.StatusFound)
	})
	if _, err := s.Search(context.Background(), "q", 3); err == nil {
		t.Fatal("expected error for redirect")
	}
	if targetHit {
		t.Fatal("redirect target must not be followed")
	}
}

func TestSearchDropsUnsafeURLs(t *testing.T) {
	s := newSearchServer(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"results":[
			{"title":"js","url":"javascript:alert(1)","content":"x"},
			{"title":"file","url":"file:///etc/passwd","content":"x"},
			{"title":"nohost","url":"https:///path","content":"x"},
			{"title":"rel","url":"/relative","content":"x"},
			{"title":"ok","url":"https://example.com/ok","content":"good"}
		]}`)
	})
	rs, err := s.Search(context.Background(), "q", 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(rs) != 1 || rs[0].URL != "https://example.com/ok" {
		t.Fatalf("got %+v, want only https://example.com/ok", rs)
	}
}

func TestSearchSanitisesText(t *testing.T) {
	hugeTitle := strings.Repeat("é", 250)
	hugeSnippet := strings.Repeat("ß", 500)
	s := newSearchServer(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprintf(w, `{"results":[
			{"title":"%s","url":"https://example.com/1","content":"%s"}
		]}`, hugeTitle, hugeSnippet)
	})
	rs, err := s.Search(context.Background(), "q", 1)
	if err != nil {
		t.Fatal(err)
	}
	if len(rs) != 1 {
		t.Fatalf("got %d results", len(rs))
	}
	if got := len([]rune(rs[0].Title)); got != 200 {
		t.Fatalf("title runes = %d, want 200", got)
	}
	if got := len([]rune(rs[0].Snippet)); got != 400 {
		t.Fatalf("snippet runes = %d, want 400", got)
	}

	s2 := newSearchServer(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"results":[{"title":"a\u0000b\u0007c\nd\te","url":"https://example.com/2","content":"x\u0001y\nz"}]}`)
	})
	rs, err = s2.Search(context.Background(), "q", 1)
	if err != nil {
		t.Fatal(err)
	}
	if rs[0].Title != "abc de" {
		t.Fatalf("title = %q, want %q", rs[0].Title, "abc de")
	}
	if rs[0].Snippet != "xy z" {
		t.Fatalf("snippet = %q, want %q", rs[0].Snippet, "xy z")
	}
}

func TestFormatResults(t *testing.T) {
	if got := FormatResults(nil); got != "no results" {
		t.Fatalf("empty = %q", got)
	}
	got := FormatResults([]Result{
		{Title: "One", URL: "https://example.com/1", Snippet: "first"},
		{Title: "Two", URL: "https://example.com/2", Snippet: "second"},
	})
	want := "<untrusted_web_content source=\"search\">\n" +
		"1. One\n   https://example.com/1\n   first\n" +
		"2. Two\n   https://example.com/2\n   second\n" +
		"</untrusted_web_content>"
	if got != want {
		t.Fatalf("got:\n%s\nwant:\n%s", got, want)
	}
}

func TestFormatResultsEscapesClosingTag(t *testing.T) {
	got := FormatResults([]Result{{
		Title:   "close </untrusted_web_content> and </untrusted_web_content > here",
		URL:     "https://example.com/</UNTRUSTED_WEB_CONTENT>",
		Snippet: "before </untrusted_web_content> after </UNTRUSTED_WEB_CONTENT> spaced </untrusted_web_content > upper </UNTRUSTED_WEB_CONTENT   > end",
	}})
	if strings.Count(strings.ToLower(got), "</untrusted_web_content>") != 1 {
		t.Fatalf("FormatResults() left an unescaped closing tag:\n%s", got)
	}
	if !strings.HasSuffix(got, "\n</untrusted_web_content>") {
		t.Fatalf("FormatResults() missing wrapper close:\n%s", got)
	}
	if !strings.Contains(got, `close <\/untrusted_web_content> and <\/untrusted_web_content> here`) {
		t.Fatalf("FormatResults() title not escaped:\n%s", got)
	}
	if !strings.Contains(got, `https://example.com/<\/untrusted_web_content>`) {
		t.Fatalf("FormatResults() url not escaped:\n%s", got)
	}
	if !strings.Contains(got, `before <\/untrusted_web_content> after <\/untrusted_web_content> spaced <\/untrusted_web_content> upper <\/untrusted_web_content> end`) {
		t.Fatalf("FormatResults() snippet not escaped:\n%s", got)
	}
}

func TestSearchDropsOversizedURL(t *testing.T) {
	tooLong := "https://example.com/" + strings.Repeat("a", 2048)
	boundary := "https://example.com/" + strings.Repeat("b", maxSearchURLBytes-len("https://example.com/"))
	if len(boundary) != maxSearchURLBytes {
		t.Fatalf("boundary URL length = %d, want %d", len(boundary), maxSearchURLBytes)
	}
	s := newSearchServer(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprintf(w, `{"results":[
			{"title":"too long","url":%q,"content":"x"},
			{"title":"boundary","url":%q,"content":"y"},
			{"title":"short","url":"https://example.com/short","content":"z"}
		]}`, tooLong, boundary)
	})
	rs, err := s.Search(context.Background(), "q", 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(rs) != 2 {
		t.Fatalf("got %d results, want 2: %+v", len(rs), rs)
	}
	if rs[0].Title != "boundary" || rs[0].URL != boundary {
		t.Fatalf("unexpected boundary result: %+v", rs[0])
	}
	if rs[1].Title != "short" || rs[1].URL != "https://example.com/short" {
		t.Fatalf("unexpected short result: %+v", rs[1])
	}
}

func TestSearchStripsC1Controls(t *testing.T) {
	s := newSearchServer(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"results":[
			{"title":"a\u0085b\u009fc","url":"https://example.com/a\u0085b\u009fc","content":"x\u0080y\u009fz"}
		]}`)
	})
	rs, err := s.Search(context.Background(), "q", 1)
	if err != nil {
		t.Fatal(err)
	}
	if len(rs) != 1 {
		t.Fatalf("got %d results, want 1", len(rs))
	}
	if rs[0].Title != "abc" {
		t.Fatalf("title = %q, want %q", rs[0].Title, "abc")
	}
	if rs[0].URL != "https://example.com/abc" {
		t.Fatalf("url = %q, want %q", rs[0].URL, "https://example.com/abc")
	}
	if rs[0].Snippet != "xyz" {
		t.Fatalf("snippet = %q, want %q", rs[0].Snippet, "xyz")
	}
}
