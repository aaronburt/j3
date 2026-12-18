package server

import (
	"bytes"
	"context"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"strings"
	"testing"

	"github.com/aaronburt/j3/internal/ipc"
)

type uploadWorkspace struct {
	noWorkspace
	writes []ipc.FileWriteRequest
}

func (u *uploadWorkspace) FileWrite(_ context.Context, req ipc.FileWriteRequest) error {
	u.writes = append(u.writes, req)
	return nil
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
	if out.Name != "hello_world.bin" || out.Path != "/workspace/uploads/hello_world.bin" || out.Size != len(data) {
		t.Fatalf("upload response %+v", out)
	}
	if len(ws.writes) != 1 {
		t.Fatalf("writes %d", len(ws.writes))
	}
	write := ws.writes[0]
	if write.Path != "/workspace/uploads/hello_world.bin" || !write.CreateDirs || !bytes.Equal(write.ContentBytes, data) || write.Content != "" {
		t.Fatalf("workspace write %+v", write)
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
