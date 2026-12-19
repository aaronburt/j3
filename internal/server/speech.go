package server

import (
	"context"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"

	"github.com/aaronburt/j3/internal/config"
	"github.com/aaronburt/j3/internal/llm"
)

type speechClient interface {
	SynthesizeSpeech(ctx context.Context, provider, model, voice, text string) (llm.SpeechResult, error)
}

type speechStreamClient interface {
	SynthesizeSpeechStream(ctx context.Context, provider, model, voice, text string, onChunk func([]byte) error) (llm.SpeechResult, error)
}

type speechRequest struct {
	Text  string `json:"text"`
	Voice string `json:"voice,omitempty"`
}

func (s *Server) synthesizeSpeech(w http.ResponseWriter, r *http.Request) {
	if s.Agent == nil || s.Agent.LLM == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "speech synthesis is not available"})
		return
	}
	ssc, hasStream := s.Agent.LLM.(speechStreamClient)
	sc, hasBuffered := s.Agent.LLM.(speechClient)
	if !hasStream && !hasBuffered {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "speech synthesis is not supported by the active LLM client"})
		return
	}
	rc := s.Config.Load()
	provider, model, ok := config.ParseModelRef(rc.Media.AudioOut)
	if !ok {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "audio output model is not configured in settings"})
		return
	}
	var req speechRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, llm.MaxSpeechTextBytes+(4<<10))).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	text := strings.TrimSpace(req.Text)
	if text == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "text is required"})
		return
	}
	if len(text) > llm.MaxSpeechTextBytes {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "text exceeds maximum length"})
		return
	}
	voice := strings.TrimSpace(req.Voice)
	if voice == "" {
		voice = rc.Media.AudioOutVoice
	}
	if hasStream {
		flusher, _ := w.(http.Flusher)
		started := false
		_, err := ssc.SynthesizeSpeechStream(r.Context(), provider, model, voice, text, func(chunk []byte) error {
			if len(chunk) == 0 {
				return nil
			}
			if !started {
				started = true
				w.Header().Set("Content-Type", "audio/mpeg")
				w.Header().Set("X-Content-Type-Options", "nosniff")
				w.Header().Set("Cache-Control", "no-store")
				w.WriteHeader(http.StatusOK)
			}
			if _, werr := w.Write(chunk); werr != nil {
				return werr
			}
			if flusher != nil {
				flusher.Flush()
			}
			return nil
		})
		if err != nil && !started {
			writeJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
		}
		return
	}
	res, err := sc.SynthesizeSpeech(r.Context(), provider, model, voice, text)
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
		return
	}
	ct := res.ContentType
	if ct == "" {
		ct = "audio/mpeg"
	}
	w.Header().Set("Content-Type", ct)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Length", strconv.Itoa(len(res.Audio)))
	w.WriteHeader(http.StatusOK)
	w.Write(res.Audio)
}
