package llm

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"path"
	"strings"

	"github.com/maximhq/bifrost/core/schemas"
)

const (
	MaxMediaBytes      = 10 << 20
	MaxSpeechTextBytes = 16 << 10

	defaultVisionPrompt = "Describe what is visible in this image clearly and accurately, including any legible text, error messages, diagrams, or UI elements."
	defaultAudioPrompt  = "Transcribe this audio accurately. Output only the transcript."
	ocrChatPrompt       = "Extract all text from this image exactly as written, preserving reading order and layout. Use Markdown for headings, lists and tables. Output only the extracted text, with no commentary."
)

type SpeechResult struct {
	Audio       []byte
	ContentType string
	TokensIn    int
	TokensOut   int
	CostUSD     float64
}

var allowedImageMIMEs = map[string]struct{}{
	"image/png":  {},
	"image/jpeg": {},
	"image/webp": {},
	"image/gif":  {},
}

func IsAllowedImageMIME(mimeType string) bool {
	mimeType = strings.ToLower(strings.TrimSpace(mimeType))
	_, ok := allowedImageMIMEs[mimeType]
	return ok
}

func AudioFormatFromFile(filename, mimeType string) string {
	switch strings.ToLower(strings.TrimSpace(mimeType)) {
	case "audio/mpeg", "audio/mp3":
		return "mp3"
	case "audio/wav", "audio/x-wav", "audio/wave":
		return "wav"
	case "audio/ogg":
		return "ogg"
	case "audio/mp4", "audio/x-m4a", "audio/m4a":
		return "m4a"
	case "audio/webm":
		return "webm"
	case "audio/flac":
		return "flac"
	}
	switch strings.ToLower(path.Ext(filename)) {
	case ".mp3":
		return "mp3"
	case ".wav":
		return "wav"
	case ".ogg":
		return "ogg"
	case ".m4a":
		return "m4a"
	case ".mp4":
		return "mp4"
	case ".webm":
		return "webm"
	case ".flac":
		return "flac"
	}
	return ""
}

func chatResponseText(resp *schemas.BifrostChatResponse) string {
	if resp == nil || len(resp.Choices) == 0 {
		return ""
	}
	var out strings.Builder
	for _, ch := range resp.Choices {
		ns := ch.ChatNonStreamResponseChoice
		if ns == nil || ns.Message == nil || ns.Message.Content == nil {
			continue
		}
		if ns.Message.Content.ContentStr != nil {
			out.WriteString(*ns.Message.Content.ContentStr)
			continue
		}
		for _, blk := range ns.Message.Content.ContentBlocks {
			if blk.Text != nil {
				out.WriteString(*blk.Text)
			}
		}
	}
	return out.String()
}

func (c *Client) chatTurnFromResponse(provider, model string, resp *schemas.BifrostChatResponse) Turn {
	var turn Turn
	if resp == nil {
		return turn
	}
	turn.Text = chatResponseText(resp)
	servedProvider, servedModel := provider, model
	if p := resp.ExtraFields.RoutingInfo.Provider; p != "" {
		servedProvider = string(p)
	}
	if resp.Model != "" {
		servedModel = resp.Model
	} else if m := resp.ExtraFields.RoutingInfo.Model; m != "" {
		servedModel = m
	}
	var reportedCost float64
	if resp.Usage != nil {
		turn.TokensIn = resp.Usage.PromptTokens
		turn.TokensOut = resp.Usage.CompletionTokens
		if resp.Usage.Cost != nil && resp.Usage.Cost.TotalCost > 0 {
			reportedCost = resp.Usage.Cost.TotalCost
		}
	}
	if reportedCost > 0 {
		turn.CostUSD = reportedCost
	} else {
		turn.CostUSD = c.resolveCost(servedProvider, servedModel, turn.TokensIn, turn.TokensOut)
	}
	return turn
}

func (c *Client) ensureProvider(provider string) error {
	if _, ok := c.cfg.Load().Providers[provider]; !ok {
		return fmt.Errorf("provider %q is not configured", provider)
	}
	return nil
}

func (c *Client) AnalyzeImage(ctx context.Context, provider, model string, imageBytes []byte, mimeType, prompt string) (Turn, error) {
	if err := c.ensureProvider(provider); err != nil {
		return Turn{}, err
	}
	if len(imageBytes) == 0 {
		return Turn{}, errors.New("image is empty")
	}
	if len(imageBytes) > MaxMediaBytes {
		return Turn{}, fmt.Errorf("image exceeds %d byte limit", MaxMediaBytes)
	}
	mimeType = strings.ToLower(strings.TrimSpace(mimeType))
	if !IsAllowedImageMIME(mimeType) {
		return Turn{}, fmt.Errorf("unsupported image type %q", mimeType)
	}
	if strings.TrimSpace(prompt) == "" {
		prompt = defaultVisionPrompt
	}
	dataURL := "data:" + mimeType + ";base64," + base64.StdEncoding.EncodeToString(imageBytes)
	req := &schemas.BifrostChatRequest{
		Provider: schemas.ModelProvider(provider),
		Model:    model,
		Input: []schemas.ChatMessage{{
			Role: schemas.ChatMessageRoleUser,
			Content: &schemas.ChatMessageContent{
				ContentBlocks: []schemas.ChatContentBlock{
					{Type: schemas.ChatContentBlockTypeText, Text: &prompt},
					{Type: schemas.ChatContentBlockTypeImage, ImageURLStruct: &schemas.ChatInputImage{URL: dataURL}},
				},
			},
		}},
	}
	b, _, release, err := c.acquire()
	if err != nil {
		return Turn{}, err
	}
	defer release()
	bctx := schemas.NewBifrostContext(ctx, schemas.NoDeadline)
	resp, berr := b.ChatCompletionRequest(bctx, req)
	if berr != nil {
		return Turn{}, imageRejectedError(berr, provider, model)
	}
	return c.chatTurnFromResponse(provider, model, resp), nil
}

// imageRejectedError rewrites the gateway's "content.type ... allowed values:
// ['text']" rejection, which means the model is text-only, into an actionable
// message. The image content part itself is the standard OpenAI format.
func imageRejectedError(berr *schemas.BifrostError, provider, model string) error {
	err := bifrostError(berr)
	msg := strings.ToLower(err.Error())
	if strings.Contains(msg, "content.type") && strings.Contains(msg, "allowed values") {
		return fmt.Errorf("model %s/%s does not accept image input (text-only); choose a vision-capable model for vision/OCR in Settings: %w", provider, model, err)
	}
	return err
}

func isUnsupportedOperation(berr *schemas.BifrostError) bool {
	if berr == nil || berr.Error == nil {
		return false
	}
	if berr.Error.Code != nil && *berr.Error.Code == "unsupported_operation" {
		return true
	}
	return strings.Contains(berr.Error.Message, "is not supported by")
}

func (c *Client) TranscribeAudio(ctx context.Context, provider, model, mode string, audioBytes []byte, filename, mimeType, prompt string) (Turn, error) {
	if err := c.ensureProvider(provider); err != nil {
		return Turn{}, err
	}
	if len(audioBytes) == 0 {
		return Turn{}, errors.New("audio is empty")
	}
	if len(audioBytes) > MaxMediaBytes {
		return Turn{}, fmt.Errorf("audio exceeds %d byte limit", MaxMediaBytes)
	}
	format := AudioFormatFromFile(filename, mimeType)
	if format == "" {
		return Turn{}, fmt.Errorf("unsupported audio format for %q", filename)
	}
	if mode == "chat_audio" {
		return c.transcribeViaChatAudio(ctx, provider, model, audioBytes, format, prompt)
	}
	params := &schemas.TranscriptionParameters{Format: &format}
	if trimmed := strings.TrimSpace(prompt); trimmed != "" {
		params.Prompt = &trimmed
	}
	if filename == "" {
		filename = "audio." + format
	}
	req := &schemas.BifrostTranscriptionRequest{
		Provider: schemas.ModelProvider(provider),
		Model:    model,
		Input: &schemas.TranscriptionInput{
			File:     audioBytes,
			Filename: filename,
		},
		Params: params,
	}
	b, _, release, err := c.acquire()
	if err != nil {
		return Turn{}, err
	}
	defer release()
	bctx := schemas.NewBifrostContext(ctx, schemas.NoDeadline)
	resp, berr := b.TranscriptionRequest(bctx, req)
	if berr != nil {
		return Turn{}, bifrostError(berr)
	}
	var turn Turn
	if resp != nil {
		turn.Text = resp.Text
		if resp.Usage != nil {
			if resp.Usage.InputTokens != nil {
				turn.TokensIn = *resp.Usage.InputTokens
			}
			if resp.Usage.OutputTokens != nil {
				turn.TokensOut = *resp.Usage.OutputTokens
			}
			if resp.Usage.Cost != nil && resp.Usage.Cost.TotalCost > 0 {
				turn.CostUSD = resp.Usage.Cost.TotalCost
			}
		}
		if turn.CostUSD == 0 && (turn.TokensIn > 0 || turn.TokensOut > 0) {
			turn.CostUSD = c.resolveCost(provider, model, turn.TokensIn, turn.TokensOut)
		}
	}
	return turn, nil
}

func (c *Client) transcribeViaChatAudio(ctx context.Context, provider, model string, audioBytes []byte, format, prompt string) (Turn, error) {
	instruction := defaultAudioPrompt
	if trimmed := strings.TrimSpace(prompt); trimmed != "" {
		instruction = trimmed
	}
	b64 := base64.StdEncoding.EncodeToString(audioBytes)
	req := &schemas.BifrostChatRequest{
		Provider: schemas.ModelProvider(provider),
		Model:    model,
		Input: []schemas.ChatMessage{{
			Role: schemas.ChatMessageRoleUser,
			Content: &schemas.ChatMessageContent{
				ContentBlocks: []schemas.ChatContentBlock{
					{Type: schemas.ChatContentBlockTypeText, Text: &instruction},
					{Type: schemas.ChatContentBlockTypeInputAudio, InputAudio: &schemas.ChatInputAudio{Data: b64, Format: &format}},
				},
			},
		}},
	}
	b, _, release, err := c.acquire()
	if err != nil {
		return Turn{}, err
	}
	defer release()
	bctx := schemas.NewBifrostContext(ctx, schemas.NoDeadline)
	resp, berr := b.ChatCompletionRequest(bctx, req)
	if berr != nil {
		return Turn{}, bifrostError(berr)
	}
	return c.chatTurnFromResponse(provider, model, resp), nil
}

func (c *Client) SynthesizeSpeech(ctx context.Context, provider, model, voice, text string) (SpeechResult, error) {
	if err := c.ensureProvider(provider); err != nil {
		return SpeechResult{}, err
	}
	text = strings.TrimSpace(text)
	if text == "" {
		return SpeechResult{}, errors.New("text is required")
	}
	if len(text) > MaxSpeechTextBytes {
		return SpeechResult{}, fmt.Errorf("text exceeds %d byte limit", MaxSpeechTextBytes)
	}
	params := &schemas.SpeechParameters{ResponseFormat: "mp3"}
	if v := strings.TrimSpace(voice); v != "" {
		params.VoiceConfig = &schemas.SpeechVoiceInput{Voice: &v}
	}
	req := &schemas.BifrostSpeechRequest{
		Provider: schemas.ModelProvider(provider),
		Model:    model,
		Input:    &schemas.SpeechInput{Input: text},
		Params:   params,
	}
	b, _, release, err := c.acquire()
	if err != nil {
		return SpeechResult{}, err
	}
	defer release()
	bctx := schemas.NewBifrostContext(ctx, schemas.NoDeadline)
	resp, berr := b.SpeechRequest(bctx, req)
	if berr != nil {
		return SpeechResult{}, bifrostError(berr)
	}
	if resp == nil || len(resp.Audio) == 0 {
		return SpeechResult{}, errors.New("speech provider returned empty audio")
	}
	out := SpeechResult{
		Audio:       resp.Audio,
		ContentType: "audio/mpeg",
	}
	if resp.Usage != nil {
		out.TokensIn = resp.Usage.InputTokens
		out.TokensOut = resp.Usage.OutputTokens
		if resp.Usage.Cost != nil && resp.Usage.Cost.TotalCost > 0 {
			out.CostUSD = resp.Usage.Cost.TotalCost
		}
	}
	if out.CostUSD == 0 && (out.TokensIn > 0 || out.TokensOut > 0) {
		out.CostUSD = c.resolveCost(provider, model, out.TokensIn, out.TokensOut)
	}
	return out, nil
}

func (c *Client) SynthesizeSpeechStream(ctx context.Context, provider, model, voice, text string, onChunk func([]byte) error) (SpeechResult, error) {
	if err := c.ensureProvider(provider); err != nil {
		return SpeechResult{}, err
	}
	text = strings.TrimSpace(text)
	if text == "" {
		return SpeechResult{}, errors.New("text is required")
	}
	if len(text) > MaxSpeechTextBytes {
		return SpeechResult{}, fmt.Errorf("text exceeds %d byte limit", MaxSpeechTextBytes)
	}
	params := &schemas.SpeechParameters{ResponseFormat: "mp3"}
	if v := strings.TrimSpace(voice); v != "" {
		params.VoiceConfig = &schemas.SpeechVoiceInput{Voice: &v}
	}
	req := &schemas.BifrostSpeechRequest{
		Provider: schemas.ModelProvider(provider),
		Model:    model,
		Input:    &schemas.SpeechInput{Input: text},
		Params:   params,
	}
	b, _, release, err := c.acquire()
	if err != nil {
		return SpeechResult{}, err
	}
	streamCtx, cancelStream := context.WithCancel(ctx)
	bctx := schemas.NewBifrostContext(streamCtx, schemas.NoDeadline)
	stream, berr := b.SpeechStreamRequest(bctx, req)
	if berr != nil {
		cancelStream()
		release()
		// Fall back to buffered synthesis when streaming is unsupported.
		res, ferr := c.SynthesizeSpeech(ctx, provider, model, voice, text)
		if ferr != nil {
			return SpeechResult{}, ferr
		}
		if onChunk != nil {
			if cerr := onChunk(res.Audio); cerr != nil {
				return SpeechResult{}, cerr
			}
		}
		return res, nil
	}
	defer func() {
		cancelStream()
		release()
	}()

	var out SpeechResult
	out.ContentType = "audio/mpeg"
	emitted := false
	for chunk := range stream {
		if chunk.BifrostError != nil {
			err := bifrostError(chunk.BifrostError)
			cancelStream()
			for range stream {
			}
			if !emitted {
				res, ferr := c.SynthesizeSpeech(ctx, provider, model, voice, text)
				if ferr != nil {
					return SpeechResult{}, ferr
				}
				if onChunk != nil {
					if cerr := onChunk(res.Audio); cerr != nil {
						return SpeechResult{}, cerr
					}
				}
				return res, nil
			}
			return out, err
		}
		sr := chunk.BifrostSpeechStreamResponse
		if sr == nil {
			continue
		}
		if len(sr.Audio) > 0 {
			emitted = true
			if onChunk != nil {
				if cerr := onChunk(sr.Audio); cerr != nil {
					cancelStream()
					for range stream {
					}
					return out, cerr
				}
			}
		}
		if sr.Usage != nil {
			out.TokensIn = sr.Usage.InputTokens
			out.TokensOut = sr.Usage.OutputTokens
			if sr.Usage.Cost != nil && sr.Usage.Cost.TotalCost > 0 {
				out.CostUSD = sr.Usage.Cost.TotalCost
			}
		}
	}
	if err := ctx.Err(); err != nil {
		return out, err
	}
	if !emitted {
		res, ferr := c.SynthesizeSpeech(ctx, provider, model, voice, text)
		if ferr != nil {
			return SpeechResult{}, ferr
		}
		if onChunk != nil {
			if cerr := onChunk(res.Audio); cerr != nil {
				return SpeechResult{}, cerr
			}
		}
		return res, nil
	}
	if out.CostUSD == 0 && (out.TokensIn > 0 || out.TokensOut > 0) {
		out.CostUSD = c.resolveCost(provider, model, out.TokensIn, out.TokensOut)
	}
	return out, nil
}

func IsAllowedOCRMIME(mimeType string) bool {
	mimeType = strings.ToLower(strings.TrimSpace(mimeType))
	return mimeType == "application/pdf" || IsAllowedImageMIME(mimeType)
}

func formatOCRPages(pages []schemas.OCRPage) string {
	if len(pages) == 0 {
		return ""
	}
	if len(pages) == 1 {
		return strings.TrimSpace(pages[0].Markdown)
	}
	var b strings.Builder
	for i, p := range pages {
		if i > 0 {
			b.WriteString("\n\n")
		}
		fmt.Fprintf(&b, "## Page %d\n%s", p.Index+1, strings.TrimSpace(p.Markdown))
	}
	return b.String()
}

func (c *Client) ExtractOCR(ctx context.Context, provider, model string, data []byte, mimeType string) (Turn, error) {
	if err := c.ensureProvider(provider); err != nil {
		return Turn{}, err
	}
	if len(data) == 0 {
		return Turn{}, errors.New("document is empty")
	}
	if len(data) > MaxMediaBytes {
		return Turn{}, fmt.Errorf("document exceeds %d byte limit", MaxMediaBytes)
	}
	mimeType = strings.ToLower(strings.TrimSpace(mimeType))
	if !IsAllowedOCRMIME(mimeType) {
		return Turn{}, fmt.Errorf("unsupported OCR document type %q", mimeType)
	}
	dataURL := "data:" + mimeType + ";base64," + base64.StdEncoding.EncodeToString(data)
	doc := schemas.OCRDocument{Type: schemas.OCRDocumentTypeImageURL, ImageURL: &dataURL}
	if mimeType == "application/pdf" {
		doc = schemas.OCRDocument{Type: schemas.OCRDocumentTypeDocumentURL, DocumentURL: &dataURL}
	}
	req := &schemas.BifrostOCRRequest{
		Provider: schemas.ModelProvider(provider),
		Model:    model,
		Document: doc,
	}
	b, _, release, err := c.acquire()
	if err != nil {
		return Turn{}, err
	}
	released := false
	defer func() {
		if !released {
			release()
		}
	}()
	bctx := schemas.NewBifrostContext(ctx, schemas.NoDeadline)
	resp, berr := b.OCRRequest(bctx, req)
	if berr != nil {
		if isUnsupportedOperation(berr) {
			// Provider has no dedicated OCR endpoint (e.g. opencode-go): fall
			// back to a multimodal chat model prompted to transcribe.
			release()
			released = true
			if mimeType == "application/pdf" {
				return Turn{}, fmt.Errorf("provider %q has no OCR endpoint and PDFs cannot be sent as images; use an OCR-capable provider (e.g. mistral) for PDFs", provider)
			}
			return c.AnalyzeImage(ctx, provider, model, data, mimeType, ocrChatPrompt)
		}
		return Turn{}, bifrostError(berr)
	}
	var turn Turn
	if resp != nil {
		turn.Text = formatOCRPages(resp.Pages)
		if resp.UsageInfo != nil && resp.UsageInfo.Cost != nil && resp.UsageInfo.Cost.TotalCost > 0 {
			turn.CostUSD = resp.UsageInfo.Cost.TotalCost
		}
	}
	return turn, nil
}
