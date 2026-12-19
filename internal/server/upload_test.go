package server

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"strconv"
	"strings"
	"testing"

	"github.com/aaronburt/j3/internal/agent"
	"github.com/aaronburt/j3/internal/ipc"
)

type uploadWorkspace struct {
	noWorkspace
	writes []ipc.FileWriteRequest
	files  map[string][]byte
}

func (u *uploadWorkspace) FileWrite(_ context.Context, req ipc.FileWriteRequest) error {
	u.writes = append(u.writes, req)
	if u.files == nil {
		u.files = map[string][]byte{}
	}
	u.files[req.Path] = append([]byte(nil), req.ContentBytes...)
	return nil
}

func (u *uploadWorkspace) FileReadBytes(_ context.Context, req ipc.FileReadBytesRequest) ([]byte, error) {
	if u.files != nil {
		if b, ok := u.files[req.Path]; ok {
			return b, nil
		}
	}
	return nil, http.ErrMissingFile
}

func multipartBody(t *testing.T, field, filename string, data []byte) (*bytes.Buffer, string) {
	t.Helper()
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	h := make(textproto.MIMEHeader)
	h.Set("Content-Disposition", `form-data; name="`+field+`"; filename="`+filename+`"`)
	h.Set("Content-Type", "application/octet-stream")
	part, err := w.CreatePart(h)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := part.Write(data); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return &buf, w.FormDataContentType()
}

func TestUploadFile(t *testing.T) {
	ws := &uploadWorkspace{}
	ts, _ := newTestServerWith(t, &fakeLLM{}, func(srv *Server) {
		srv.Agent.Workspace = ws
	})
	client := loginClient(t, ts)
	data := []byte{0, 1, 2, 0xff, 'h', 'i'}
	body, contentType := multipartBody(t, "file", "hello world.bin", data)
	req, err := http.NewRequest(http.MethodPost, ts.URL+"/api/uploads", body)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", contentType)
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusCreated {
		var msg map[string]string
		json.NewDecoder(resp.Body).Decode(&msg)
		t.Fatalf("status %d %v", resp.StatusCode, msg)
	}
	var out uploadJSON
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		t.Fatal(err)
	}
	if out.Name != "hello_world.bin" || !strings.HasPrefix(out.Path, "/workspace/uploads/") || !strings.HasSuffix(out.Path, "-hello_world.bin") || out.Size != len(data) {
		t.Fatalf("upload response %+v", out)
	}
	if len(ws.writes) != 1 {
		t.Fatalf("writes %d", len(ws.writes))
	}
	write := ws.writes[0]
	if write.Path != out.Path || !write.CreateDirs || !bytes.Equal(write.ContentBytes, data) || write.Content != "" {
		t.Fatalf("workspace write %+v", write)
	}

	// Second upload with the same filename produces a distinct path.
	body2, ct2 := multipartBody(t, "file", "hello world.bin", data)
	req2, _ := http.NewRequest(http.MethodPost, ts.URL+"/api/uploads", body2)
	req2.Header.Set("Content-Type", ct2)
	resp2, err := client.Do(req2)
	if err != nil {
		t.Fatal(err)
	}
	defer resp2.Body.Close()
	var out2 uploadJSON
	if err := json.NewDecoder(resp2.Body).Decode(&out2); err != nil {
		t.Fatal(err)
	}
	if out2.Path == out.Path {
		t.Fatalf("expected unique path on duplicate upload, got %q", out2.Path)
	}
}

func TestUploadFileAuthAndValidation(t *testing.T) {
	ws := &uploadWorkspace{}
	ts, _ := newTestServerWith(t, &fakeLLM{}, func(srv *Server) {
		srv.Agent.Workspace = ws
	})
	client := loginClient(t, ts)

	body, contentType := multipartBody(t, "file", "a.txt", []byte("x"))
	req, _ := http.NewRequest(http.MethodPost, ts.URL+"/api/uploads", body)
	req.Header.Set("Content-Type", contentType)
	unauth, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	unauth.Body.Close()
	if unauth.StatusCode != http.StatusUnauthorized {
		t.Fatalf("unauth status %d", unauth.StatusCode)
	}

	req, _ = http.NewRequest(http.MethodPost, ts.URL+"/api/uploads", strings.NewReader("{}"))
	req.Header.Set("Content-Type", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("json upload status %d", resp.StatusCode)
	}

	body, contentType = multipartBody(t, "other", "a.txt", []byte("x"))
	req, _ = http.NewRequest(http.MethodPost, ts.URL+"/api/uploads", body)
	req.Header.Set("Content-Type", contentType)
	resp, err = client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("missing file field status %d", resp.StatusCode)
	}

	body, contentType = multipartBody(t, "file", ".", []byte("x"))
	req, _ = http.NewRequest(http.MethodPost, ts.URL+"/api/uploads", body)
	req.Header.Set("Content-Type", contentType)
	resp, err = client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("bad filename status %d", resp.StatusCode)
	}
	if len(ws.writes) != 0 {
		t.Fatalf("unexpected writes %d", len(ws.writes))
	}
}

func TestUploadFileTooLarge(t *testing.T) {
	ws := &uploadWorkspace{}
	ts, _ := newTestServerWith(t, &fakeLLM{}, func(srv *Server) {
		srv.Agent.Workspace = ws
	})
	client := loginClient(t, ts)
	body, contentType := multipartBody(t, "file", "big.bin", bytes.Repeat([]byte("a"), maxUploadBytes+1))
	req, _ := http.NewRequest(http.MethodPost, ts.URL+"/api/uploads", body)
	req.Header.Set("Content-Type", contentType)
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusRequestEntityTooLarge {
		t.Fatalf("large upload status %d", resp.StatusCode)
	}
	if len(ws.writes) != 0 {
		t.Fatalf("large upload wrote %d", len(ws.writes))
	}
}

func TestUploadFileName(t *testing.T) {
	cases := map[string]string{
		"report.pdf":          "report.pdf",
		"my report (1).txt":   "my_report__1_.txt",
		"../../etc/passwd":    "passwd",
		`C:\tmp\photo.png`:    "photo.png",
		".":                   "",
		"..":                  "",
		"":                    "",
		"hidden.file-ä.txt":   "hidden.file-ä.txt",
		"surprise/../../x.sh": "x.sh",
	}
	for raw, want := range cases {
		if got := uploadFileName(raw); got != want {
			t.Errorf("%q: got %q want %q", raw, got, want)
		}
	}
	cjk := strings.Repeat("日", 120)
	got := uploadFileName(cjk)
	if len(got) == 0 || len(got) > maxUploadNameBytes {
		t.Fatalf("cjk filename byte len = %d, want 1..%d", len(got), maxUploadNameBytes)
	}
}

func TestGetUploadSecurityAndMIME(t *testing.T) {
	ws := &uploadWorkspace{files: map[string][]byte{
		"/workspace/uploads/12345678-pic.png":   {0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n', 0, 0, 0, 0x0d, 'I', 'H', 'D', 'R'},
		"/workspace/uploads/12345678-evil.svg":  []byte(`<svg xmlns="http://www.w3.org/2000/svg"><script>alert(1)</script></svg>`),
		"/workspace/uploads/12345678-fake.png":  []byte(`<html><body>not a png</body></html>`),
		"/workspace/uploads/12345678-audio.mp3": {0x00, 0x01, 0x02, 0x03, 0xff},
		"/workspace/uploads/12345678-r.html":    []byte(`<!doctype html><html><body>report</body></html>`),
	}}
	ts, _ := newTestServerWith(t, &fakeLLM{}, func(srv *Server) {
		srv.Agent.Workspace = ws
	})
	client := loginClient(t, ts)

	// .html -> inline text/html but locked down by a sandboxing CSP
	resp0, err := client.Get(ts.URL + "/api/uploads/12345678-r.html")
	if err != nil {
		t.Fatal(err)
	}
	resp0.Body.Close()
	csp := resp0.Header.Get("Content-Security-Policy")
	if resp0.StatusCode != http.StatusOK || !strings.HasPrefix(resp0.Header.Get("Content-Type"), "text/html") ||
		!strings.HasPrefix(csp, "sandbox allow-scripts;") || strings.Contains(csp, "allow-same-origin") || !strings.Contains(csp, "connect-src 'none'") {
		t.Fatalf("html headers=%v status=%d", resp0.Header, resp0.StatusCode)
	}

	// ?embed=1 appends the height-reporting script, with a matching Content-Length
	respE, err := client.Get(ts.URL + "/api/uploads/12345678-r.html?embed=1")
	if err != nil {
		t.Fatal(err)
	}
	embedBody, _ := io.ReadAll(respE.Body)
	respE.Body.Close()
	if !strings.Contains(string(embedBody), "jammyFrameHeight") || respE.Header.Get("Content-Length") != strconv.Itoa(len(embedBody)) {
		t.Fatalf("embed body=%q headers=%v", embedBody, respE.Header)
	}

	// Valid PNG -> inline image/png + nosniff
	resp, err := client.Get(ts.URL + "/api/uploads/12345678-pic.png")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || resp.Header.Get("Content-Type") != "image/png" || resp.Header.Get("X-Content-Type-Options") != "nosniff" || !strings.HasPrefix(resp.Header.Get("Content-Disposition"), "inline;") {
		t.Fatalf("png headers=%v status=%d", resp.Header, resp.StatusCode)
	}

	// SVG -> forced download as octet-stream
	resp, err = client.Get(ts.URL + "/api/uploads/12345678-evil.svg")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || resp.Header.Get("Content-Type") != "application/octet-stream" || !strings.HasPrefix(resp.Header.Get("Content-Disposition"), "attachment;") {
		t.Fatalf("svg headers=%v status=%d", resp.Header, resp.StatusCode)
	}

	// HTML disguised with .png extension -> forced download as octet-stream
	resp, err = client.Get(ts.URL + "/api/uploads/12345678-fake.png")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || resp.Header.Get("Content-Type") != "application/octet-stream" || !strings.HasPrefix(resp.Header.Get("Content-Disposition"), "attachment;") {
		t.Fatalf("fake png headers=%v status=%d", resp.Header, resp.StatusCode)
	}

	// Traversal -> rejected
	for _, bad := range []string{"..%2Fsecret", "a..b.png"} {
		resp, err = client.Get(ts.URL + "/api/uploads/" + bad)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusBadRequest {
			t.Fatalf("traversal %q status=%d want 400", bad, resp.StatusCode)
		}
	}
}

func TestValidateAttachments(t *testing.T) {
	if _, err := validateAttachments([]agent.Attachment{{Name: "x", Path: "/etc/passwd"}}); err == nil {
		t.Fatal("expected error for path outside uploads")
	}
	if _, err := validateAttachments([]agent.Attachment{{Name: "x", Path: "/workspace/uploads/../x"}}); err == nil {
		t.Fatal("expected error for traversal path")
	}
	got, err := validateAttachments([]agent.Attachment{{Name: "photo.png", Path: "/workspace/uploads/abcd1234-photo.png", ContentType: "image/png"}})
	if err != nil || len(got) != 1 || got[0].Path != "/workspace/uploads/abcd1234-photo.png" {
		t.Fatalf("unexpected valid result: %+v err=%v", got, err)
	}
}
