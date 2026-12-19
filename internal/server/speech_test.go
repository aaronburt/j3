package server

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/aaronburt/j3/internal/config"
	"github.com/aaronburt/j3/internal/llm"
)

type fakeSpeechLLM struct {
	fakeLLM
	res   llm.SpeechResult
	err   error
	voice string
	text  string
}

func (f *fakeSpeechLLM) SynthesizeSpeech(_ context.Context, _, _, voice, text string) (llm.SpeechResult, error) {
	f.voice = voice
	f.text = text
	return f.res, f.err
}

type fakeStreamSpeechLLM struct {
	fakeLLM
	chunks [][]byte
	err    error
}

func (f *fakeStreamSpeechLLM) SynthesizeSpeechStream(_ context.Context, _, _, _, _ string, onChunk func([]byte) error) (llm.SpeechResult, error) {
	if f.err != nil {
		return llm.SpeechResult{}, f.err
	}
	for _, ch := range f.chunks {
		if err := onChunk(ch); err != nil {
			return llm.SpeechResult{}, err
		}
	}
	return llm.SpeechResult{ContentType: "audio/mpeg"}, nil
}

func TestSynthesizeSpeechEndpoint(t *testing.T) {
	fl := &fakeSpeechLLM{res: llm.SpeechResult{Audio: []byte("ID3mp3data"), ContentType: "audio/mpeg"}}
	ts, srv := newTestServerWith(t, fl, nil)

	// Unauthenticated -> 401
	resp, err := http.Post(ts.URL+"/api/speech", "application/json", strings.NewReader(`{"text":"hi"}`))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("unauth status %d", resp.StatusCode)
	}

	client := loginClient(t, ts)

	// Unconfigured audio_out -> 503
	status, _ := doJSON(t, client, http.MethodPost, ts.URL+"/api/speech", `{"text":"hi"}`)
	if status != http.StatusServiceUnavailable {
		t.Fatalf("unconfigured status %d, want 503", status)
	}

	rc := cloneRuntime(srv.Config.Load())
	rc.Media = config.MediaConfig{AudioOut: "openai/tts-1", AudioOutVoice: "alloy"}
	srv.Config.Store(rc)

	// Empty text -> 400
	status, _ = doJSON(t, client, http.MethodPost, ts.URL+"/api/speech", `{"text":"  "}`)
	if status != http.StatusBadRequest {
		t.Fatalf("empty text status %d, want 400", status)
	}

	// Happy path (buffered fallback) -> 200 audio/mpeg + nosniff
	req, _ := http.NewRequest(http.MethodPost, ts.URL+"/api/speech", strings.NewReader(`{"text":"Hello Jammy"}`))
	req.Header.Set("Content-Type", "application/json")
	resp, err = client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("speech status %d", resp.StatusCode)
	}
	if resp.Header.Get("Content-Type") != "audio/mpeg" || resp.Header.Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("unexpected headers: %v", resp.Header)
	}
	body, _ := io.ReadAll(resp.Body)
	if !bytes.Equal(body, []byte("ID3mp3data")) || fl.voice != "alloy" || fl.text != "Hello Jammy" {
		t.Fatalf("unexpected result body=%q voice=%q text=%q", body, fl.voice, fl.text)
	}

	// Upstream error -> 502
	fl.err = errors.New("upstream failed")
	status, _ = doJSON(t, client, http.MethodPost, ts.URL+"/api/speech", `{"text":"Hello"}`)
	if status != http.StatusBadGateway {
		t.Fatalf("upstream error status %d, want 502", status)
	}
}

func TestSynthesizeSpeechStreaming(t *testing.T) {
	fl := &fakeStreamSpeechLLM{chunks: [][]byte{[]byte("ID3"), []byte("chunk1"), []byte("chunk2")}}
	ts, srv := newTestServerWith(t, fl, nil)
	rc := cloneRuntime(srv.Config.Load())
	rc.Media = config.MediaConfig{AudioOut: "openai/tts-1"}
	srv.Config.Store(rc)
	client := loginClient(t, ts)

	req, _ := http.NewRequest(http.MethodPost, ts.URL+"/api/speech", strings.NewReader(`{"text":"stream me"}`))
	req.Header.Set("Content-Type", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK || resp.Header.Get("Content-Type") != "audio/mpeg" || resp.Header.Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("status=%d headers=%v", resp.StatusCode, resp.Header)
	}
	got, _ := io.ReadAll(resp.Body)
	if string(got) != "ID3chunk1chunk2" {
		t.Fatalf("streamed body=%q", got)
	}

	fl.err = errors.New("stream init failed")
	status, _ := doJSON(t, client, http.MethodPost, ts.URL+"/api/speech", `{"text":"fail"}`)
	if status != http.StatusBadGateway {
		t.Fatalf("pre-stream error status=%d want 502", status)
	}
}
