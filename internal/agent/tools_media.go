package agent

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"mime"
	"net/http"
	"path"
	"regexp"
	"strings"

	"github.com/aaronburt/j3/internal/config"
	"github.com/aaronburt/j3/internal/ipc"
	"github.com/aaronburt/j3/internal/llm"
	"github.com/aaronburt/j3/internal/web"
)

const (
	MaxAttachments  = 10
	uploadDirPrefix = "/workspace/uploads/"
)

type Attachment struct {
	Name        string `json:"name"`
	Path        string `json:"path"`
	ContentType string `json:"content_type,omitempty"`
}

type mediaLLM interface {
	AnalyzeImage(ctx context.Context, provider, model string, imageBytes []byte, mimeType, prompt string) (llm.Turn, error)
	TranscribeAudio(ctx context.Context, provider, model, mode string, audioBytes []byte, filename, mimeType, prompt string) (llm.Turn, error)
	SynthesizeSpeech(ctx context.Context, provider, model, voice, text string) (llm.SpeechResult, error)
}

type ocrLLM interface {
	ExtractOCR(ctx context.Context, provider, model string, data []byte, mimeType string) (llm.Turn, error)
}

type screenshotter interface {
	Screenshot(ctx context.Context, rawURL string) (web.Screenshot, error)
}

type costEmitterKey struct{}

func withCostEmitter(ctx context.Context, fn func(tokensIn, tokensOut int, costUSD float64)) context.Context {
	return context.WithValue(ctx, costEmitterKey{}, fn)
}

func emitMediaCost(ctx context.Context, tokensIn, tokensOut int, costUSD float64) {
	if tokensIn == 0 && tokensOut == 0 && costUSD == 0 {
		return
	}
	if fn, ok := ctx.Value(costEmitterKey{}).(func(int, int, float64)); ok && fn != nil {
		fn(tokensIn, tokensOut, costUSD)
	}
}

var (
	mediaClosingTag = regexp.MustCompile(`(?i)</\s*untrusted_media_content\b[^>]*>`)
	attrEscaper     = strings.NewReplacer(`"`, "&quot;", `<`, "&lt;", `>`, "&gt;")
)

func wrapUntrustedMedia(source, kind, text string) string {
	escaped := mediaClosingTag.ReplaceAllString(Truncate(strings.TrimSpace(text)), `<\/untrusted_media_content>`)
	if kind != "" {
		return `<untrusted_media_content source="` + attrEscaper.Replace(source) + `" kind="` + attrEscaper.Replace(kind) + `">` + "\n" + escaped + "\n</untrusted_media_content>"
	}
	return `<untrusted_media_content source="` + attrEscaper.Replace(source) + `">` + "\n" + escaped + "\n</untrusted_media_content>"
}

func (a *Agent) mediaConfig() config.MediaConfig {
	if a.Config == nil {
		return config.MediaConfig{}
	}
	if rc := a.Config.Load(); rc != nil {
		return rc.Media
	}
	return config.MediaConfig{}
}

func (a *Agent) hasVision() bool {
	_, _, ok := config.ParseModelRef(a.mediaConfig().Vision)
	return ok
}

func (a *Agent) hasOCR() bool {
	_, _, ok := config.ParseModelRef(a.mediaConfig().OCR)
	return ok
}

func (a *Agent) hasAudioIn() bool {
	_, _, ok := config.ParseModelRef(a.mediaConfig().AudioIn)
	return ok
}

func (a *Agent) hasAudioOut() bool {
	_, _, ok := config.ParseModelRef(a.mediaConfig().AudioOut)
	return ok
}

func detectImageMIME(filePath string, data []byte) string {
	detected := http.DetectContentType(data)
	mt, _, err := mime.ParseMediaType(detected)
	if err == nil {
		mt = strings.ToLower(mt)
	} else {
		mt = ""
	}
	if llm.IsAllowedImageMIME(mt) {
		return mt
	}
	if mt == "application/octet-stream" && strings.EqualFold(path.Ext(filePath), ".webp") {
		return "image/webp"
	}
	return ""
}

func detectOCRMIME(filePath string, data []byte) string {
	detected := http.DetectContentType(data)
	mt, _, err := mime.ParseMediaType(detected)
	if err == nil {
		mt = strings.ToLower(mt)
	} else {
		mt = ""
	}
	if llm.IsAllowedOCRMIME(mt) {
		return mt
	}
	if mt == "application/octet-stream" {
		switch strings.ToLower(path.Ext(filePath)) {
		case ".pdf":
			return "application/pdf"
		case ".webp":
			return "image/webp"
		}
	}
	return ""
}

func detectAudioMIME(filePath, declared string, data []byte) string {
	if llm.AudioFormatFromFile(filePath, declared) != "" {
		return strings.ToLower(strings.TrimSpace(declared))
	}
	detected := http.DetectContentType(data)
	mt, _, err := mime.ParseMediaType(detected)
	if err == nil && llm.AudioFormatFromFile(filePath, mt) != "" {
		return strings.ToLower(mt)
	}
	return ""
}

func isImageAttachment(att Attachment) bool {
	mt := strings.ToLower(strings.TrimSpace(att.ContentType))
	if llm.IsAllowedImageMIME(mt) {
		return true
	}
	switch strings.ToLower(path.Ext(att.Path)) {
	case ".png", ".jpg", ".jpeg", ".webp", ".gif":
		return true
	}
	return false
}

func isPDFAttachment(att Attachment) bool {
	if strings.EqualFold(strings.TrimSpace(att.ContentType), "application/pdf") {
		return true
	}
	return strings.EqualFold(path.Ext(att.Path), ".pdf")
}

func isAudioAttachment(att Attachment) bool {
	if llm.AudioFormatFromFile(att.Path, att.ContentType) != "" {
		return true
	}
	return false
}

func ocrExtract(ctx context.Context, a *Agent, raw json.RawMessage, _ string) (string, error) {
	ol, ok := a.LLM.(ocrLLM)
	if !ok {
		return "", errors.New("OCR is not available")
	}
	provider, model, ok := config.ParseModelRef(a.mediaConfig().OCR)
	if !ok {
		return "", errors.New("OCR model is not configured in settings")
	}
	var args struct {
		Path string `json:"path"`
	}
	if err := json.Unmarshal(raw, &args); err != nil {
		return "", err
	}
	if strings.TrimSpace(args.Path) == "" {
		return "", errors.New("path is required")
	}
	data, err := a.Workspace.FileReadBytes(ctx, ipc.FileReadBytesRequest{Path: args.Path, MaxBytes: llm.MaxMediaBytes})
	if err != nil {
		return "", err
	}
	mimeType := detectOCRMIME(args.Path, data)
	if mimeType == "" {
		return "", fmt.Errorf("unsupported OCR file %q (allowed: pdf, png, jpeg, webp, gif)", args.Path)
	}
	turn, err := ol.ExtractOCR(ctx, provider, model, data, mimeType)
	if err != nil {
		return "", err
	}
	emitMediaCost(ctx, turn.TokensIn, turn.TokensOut, turn.CostUSD)
	return wrapUntrustedMedia(args.Path, "ocr", turn.Text), nil
}

// attachFile copies a workspace file into the uploads folder so the UI can
// render it inline: images as <img>, HTML as a sandboxed iframe. The stored
// name is chosen here and never taken from execd.
func attachFile(ctx context.Context, a *Agent, raw json.RawMessage, _ string) (string, error) {
	var args struct {
		Path string `json:"path"`
	}
	if err := json.Unmarshal(raw, &args); err != nil {
		return "", err
	}
	if strings.TrimSpace(args.Path) == "" {
		return "", errors.New("path is required")
	}
	data, err := a.Workspace.FileReadBytes(ctx, ipc.FileReadBytesRequest{Path: args.Path, MaxBytes: llm.MaxMediaBytes})
	if err != nil {
		return "", err
	}
	if len(data) == 0 || len(data) > llm.MaxMediaBytes {
		return "", fmt.Errorf("file must be between 1 and %d bytes", llm.MaxMediaBytes)
	}
	mimeType := detectImageMIME(args.Path, data)
	if mimeType == "" && isHTMLFile(args.Path, data) {
		mimeType = "text/html"
	}
	if mimeType == "" {
		return "", fmt.Errorf("unsupported file %q (allowed: png, jpeg, webp, gif, html)", args.Path)
	}
	base := sanitizeAttachName(path.Base(strings.ReplaceAll(args.Path, "\\", "/")))
	var b [4]byte
	rand.Read(b[:])
	dest := uploadDirPrefix + hex.EncodeToString(b[:]) + "-" + base
	if err := a.Workspace.FileWrite(ctx, ipc.FileWriteRequest{Path: dest, ContentBytes: data, CreateDirs: true}); err != nil {
		return "", err
	}
	return fmt.Sprintf("attached %s (%s, %d bytes)", dest, mimeType, len(data)), nil
}

func isHTMLFile(filePath string, data []byte) bool {
	switch strings.ToLower(path.Ext(filePath)) {
	case ".html", ".htm":
	default:
		return false
	}
	mt := http.DetectContentType(data)
	return strings.HasPrefix(mt, "text/")
}

func sanitizeAttachName(name string) string {
	var sb strings.Builder
	n := 0
	for _, r := range name {
		if n >= 100 {
			break
		}
		if r < 128 && (r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '.' || r == '-' || r == '_') {
			sb.WriteRune(r)
		} else {
			sb.WriteRune('_')
		}
		n++
	}
	out := strings.Trim(sb.String(), ".")
	if out == "" {
		return "file"
	}
	return out
}

func visionAnalyze(ctx context.Context, a *Agent, raw json.RawMessage, _ string) (string, error) {
	ml, ok := a.LLM.(mediaLLM)
	if !ok {
		return "", errors.New("vision is not available")
	}
	provider, model, ok := config.ParseModelRef(a.mediaConfig().Vision)
	if !ok {
		return "", errors.New("vision model is not configured in settings")
	}
	var args struct {
		Path   string `json:"path"`
		Prompt string `json:"prompt"`
	}
	if err := json.Unmarshal(raw, &args); err != nil {
		return "", err
	}
	if strings.TrimSpace(args.Path) == "" {
		return "", errors.New("path is required")
	}
	data, err := a.Workspace.FileReadBytes(ctx, ipc.FileReadBytesRequest{Path: args.Path, MaxBytes: llm.MaxMediaBytes})
	if err != nil {
		return "", err
	}
	mimeType := detectImageMIME(args.Path, data)
	if mimeType == "" {
		return "", fmt.Errorf("unsupported image file %q (allowed: png, jpeg, webp, gif)", args.Path)
	}
	turn, err := ml.AnalyzeImage(ctx, provider, model, data, mimeType, args.Prompt)
	if err != nil {
		return "", err
	}
	emitMediaCost(ctx, turn.TokensIn, turn.TokensOut, turn.CostUSD)
	return wrapUntrustedMedia(args.Path, "image", turn.Text), nil
}

func audioTranscribe(ctx context.Context, a *Agent, raw json.RawMessage, _ string) (string, error) {
	ml, ok := a.LLM.(mediaLLM)
	if !ok {
		return "", errors.New("audio transcription is not available")
	}
	mc := a.mediaConfig()
	provider, model, ok := config.ParseModelRef(mc.AudioIn)
	if !ok {
		return "", errors.New("audio input model is not configured in settings")
	}
	var args struct {
		Path   string `json:"path"`
		Prompt string `json:"prompt"`
	}
	if err := json.Unmarshal(raw, &args); err != nil {
		return "", err
	}
	if strings.TrimSpace(args.Path) == "" {
		return "", errors.New("path is required")
	}
	data, err := a.Workspace.FileReadBytes(ctx, ipc.FileReadBytesRequest{Path: args.Path, MaxBytes: llm.MaxMediaBytes})
	if err != nil {
		return "", err
	}
	mimeType := detectAudioMIME(args.Path, "", data)
	if llm.AudioFormatFromFile(args.Path, mimeType) == "" {
		return "", fmt.Errorf("unsupported audio file %q (allowed: mp3, wav, ogg, m4a, mp4, webm, flac)", args.Path)
	}
	turn, err := ml.TranscribeAudio(ctx, provider, model, mc.EffectiveAudioInMode(), data, path.Base(args.Path), mimeType, args.Prompt)
	if err != nil {
		return "", err
	}
	emitMediaCost(ctx, turn.TokensIn, turn.TokensOut, turn.CostUSD)
	return wrapUntrustedMedia(args.Path, "audio", turn.Text), nil
}

func audioSpeak(ctx context.Context, a *Agent, raw json.RawMessage, _ string) (string, error) {
	ml, ok := a.LLM.(mediaLLM)
	if !ok {
		return "", errors.New("speech synthesis is not available")
	}
	mc := a.mediaConfig()
	provider, model, ok := config.ParseModelRef(mc.AudioOut)
	if !ok {
		return "", errors.New("audio output model is not configured in settings")
	}
	var args struct {
		Text  string `json:"text"`
		Path  string `json:"path"`
		Voice string `json:"voice"`
	}
	if err := json.Unmarshal(raw, &args); err != nil {
		return "", err
	}
	if strings.TrimSpace(args.Text) == "" {
		return "", errors.New("text is required")
	}
	voice := strings.TrimSpace(args.Voice)
	if voice == "" {
		voice = mc.AudioOutVoice
	}
	res, err := ml.SynthesizeSpeech(ctx, provider, model, voice, args.Text)
	if err != nil {
		return "", err
	}
	dest := strings.TrimSpace(args.Path)
	if dest == "" {
		var b [4]byte
		rand.Read(b[:])
		dest = uploadDirPrefix + "speech-" + hex.EncodeToString(b[:]) + ".mp3"
	}
	if err := a.Workspace.FileWrite(ctx, ipc.FileWriteRequest{
		Path:         dest,
		ContentBytes: res.Audio,
		CreateDirs:   true,
	}); err != nil {
		return "", err
	}
	emitMediaCost(ctx, res.TokensIn, res.TokensOut, res.CostUSD)
	return fmt.Sprintf("wrote %d bytes of audio to %s", len(res.Audio), dest), nil
}

func webScreenshot(ctx context.Context, a *Agent, raw json.RawMessage, _ string) (string, error) {
	sc, ok := a.Fetch.(screenshotter)
	if !ok || a.Fetch == nil {
		return "", errors.New("web screenshots are not available")
	}
	ml, ok := a.LLM.(mediaLLM)
	if !ok {
		return "", errors.New("vision is not available")
	}
	provider, model, ok := config.ParseModelRef(a.mediaConfig().Vision)
	if !ok {
		return "", errors.New("vision model is not configured in settings")
	}
	var args struct {
		URL    string `json:"url"`
		Prompt string `json:"prompt"`
	}
	if err := json.Unmarshal(raw, &args); err != nil {
		return "", err
	}
	u, ok := parseWithoutFragment(args.URL)
	if !ok {
		return "", errors.New("invalid url")
	}
	shot, err := sc.Screenshot(ctx, u.String())
	if err != nil {
		if errors.Is(err, web.ErrBlocked) {
			return "blocked by bot protection: " + u.Hostname(), nil
		}
		return "", err
	}
	prompt := strings.TrimSpace(args.Prompt)
	if prompt == "" {
		prompt = "Describe the rendered web page in this screenshot clearly, including layout, headings, main content, and any visible errors or dialogs."
	}
	turn, err := ml.AnalyzeImage(ctx, provider, model, shot.PNG, "image/png", prompt)
	if err != nil {
		return "", err
	}
	emitMediaCost(ctx, turn.TokensIn, turn.TokensOut, turn.CostUSD)
	return wrapUntrustedMedia(shot.URL, "screenshot", turn.Text), nil
}

func (a *Agent) preprocessAttachments(ctx context.Context, sessionID string, attachments []Attachment, emit func(Event)) string {
	if len(attachments) == 0 {
		return ""
	}
	mc := a.mediaConfig()
	ml, hasML := a.LLM.(mediaLLM)
	var b strings.Builder
	b.WriteString("Files uploaded to the workspace:\n")
	for _, att := range attachments {
		fmt.Fprintf(&b, "- %s\n", att.Path)
	}
	for _, att := range attachments {
		switch {
		case isImageAttachment(att):
			provider, model, ok := config.ParseModelRef(mc.Vision)
			if !ok || !hasML {
				fmt.Fprintf(&b, "\n[image attached at %s — vision model not configured]\n", att.Path)
				continue
			}
			data, err := a.Workspace.FileReadBytes(ctx, ipc.FileReadBytesRequest{Path: att.Path, MaxBytes: llm.MaxMediaBytes})
			if err != nil {
				fmt.Fprintf(&b, "\n[image attached at %s — preview failed: %s]\n", att.Path, err.Error())
				continue
			}
			mimeType := detectImageMIME(att.Path, data)
			if mimeType == "" {
				fmt.Fprintf(&b, "\n[image attached at %s — preview failed: unsupported image format]\n", att.Path)
				continue
			}
			turn, err := ml.AnalyzeImage(ctx, provider, model, data, mimeType, "")
			if err != nil {
				fmt.Fprintf(&b, "\n[image attached at %s — preview failed: %s]\n", att.Path, err.Error())
				continue
			}
			if emit != nil && (turn.TokensIn > 0 || turn.TokensOut > 0 || turn.CostUSD > 0) {
				emit(Event{Type: "cost_update", SessionID: sessionID, TokensIn: turn.TokensIn, TokensOut: turn.TokensOut, CostUSD: turn.CostUSD})
			}
			fmt.Fprintf(&b, "\n%s\n", wrapUntrustedMedia(att.Path, "image", turn.Text))

		case isPDFAttachment(att):
			ol, hasOL := a.LLM.(ocrLLM)
			provider, model, ok := config.ParseModelRef(mc.OCR)
			if !ok || !hasOL {
				fmt.Fprintf(&b, "\n[PDF attached at %s — OCR model not configured]\n", att.Path)
				continue
			}
			data, err := a.Workspace.FileReadBytes(ctx, ipc.FileReadBytesRequest{Path: att.Path, MaxBytes: llm.MaxMediaBytes})
			if err != nil {
				fmt.Fprintf(&b, "\n[PDF attached at %s — OCR failed: %s]\n", att.Path, err.Error())
				continue
			}
			turn, err := ol.ExtractOCR(ctx, provider, model, data, "application/pdf")
			if err != nil {
				fmt.Fprintf(&b, "\n[PDF attached at %s — OCR failed: %s]\n", att.Path, err.Error())
				continue
			}
			if emit != nil && (turn.TokensIn > 0 || turn.TokensOut > 0 || turn.CostUSD > 0) {
				emit(Event{Type: "cost_update", SessionID: sessionID, TokensIn: turn.TokensIn, TokensOut: turn.TokensOut, CostUSD: turn.CostUSD})
			}
			fmt.Fprintf(&b, "\n%s\n", wrapUntrustedMedia(att.Path, "ocr", turn.Text))

		case isAudioAttachment(att):
			provider, model, ok := config.ParseModelRef(mc.AudioIn)
			if !ok || !hasML {
				fmt.Fprintf(&b, "\n[audio attached at %s — audio model not configured]\n", att.Path)
				continue
			}
			data, err := a.Workspace.FileReadBytes(ctx, ipc.FileReadBytesRequest{Path: att.Path, MaxBytes: llm.MaxMediaBytes})
			if err != nil {
				fmt.Fprintf(&b, "\n[audio attached at %s — transcription failed: %s]\n", att.Path, err.Error())
				continue
			}
			mimeType := detectAudioMIME(att.Path, att.ContentType, data)
			turn, err := ml.TranscribeAudio(ctx, provider, model, mc.EffectiveAudioInMode(), data, path.Base(att.Path), mimeType, "")
			if err != nil {
				fmt.Fprintf(&b, "\n[audio attached at %s — transcription failed: %s]\n", att.Path, err.Error())
				continue
			}
			if emit != nil && (turn.TokensIn > 0 || turn.TokensOut > 0 || turn.CostUSD > 0) {
				emit(Event{Type: "cost_update", SessionID: sessionID, TokensIn: turn.TokensIn, TokensOut: turn.TokensOut, CostUSD: turn.CostUSD})
			}
			fmt.Fprintf(&b, "\n%s\n", wrapUntrustedMedia(att.Path, "audio", turn.Text))
		}
	}
	return b.String()
}
