package server

import (
	"net/http"
	"strings"
	"unicode"

	"github.com/maximhq/bifrost/core/schemas"
)

type providerPreset struct {
	ID      string `json:"id"`
	Label   string `json:"label"`
	BaseURL string `json:"base_url,omitempty"`
}

var providerPresetBaseURLs = map[string]string{
	"openai":         "https://api.openai.com",
	"anthropic":      "https://api.anthropic.com",
	"cohere":         "https://api.cohere.ai",
	"mistral":        "https://api.mistral.ai",
	"opencode-go":    "https://opencode.ai/zen/go",
	"opencode-zen":   "https://opencode.ai/zen",
	"groq":           "https://api.groq.com/openai",
	"parasail":       "https://api.parasail.io",
	"perplexity":     "https://api.perplexity.ai",
	"cerebras":       "https://api.cerebras.ai",
	"deepseek":       "https://api.deepseek.com",
	"gemini":         "https://generativelanguage.googleapis.com/v1beta",
	"openrouter":     "https://openrouter.ai/api",
	"elevenlabs":     "https://api.elevenlabs.io",
	"huggingface":    "https://router.huggingface.co",
	"nebius":         "https://api.tokenfactory.nebius.com",
	"xai":            "https://api.x.ai",
	"replicate":      "https://api.replicate.com",
	"runway":         "https://api.dev.runwayml.com",
	"runware":        "https://api.runware.ai/v1",
	"fireworks":      "https://api.fireworks.ai/inference",
	"sarvam":         "https://api.sarvam.ai",
	"wafer":          "https://pass.wafer.ai/v1",
	"github-copilot": "https://api.githubcopilot.com",
	"cloudflare":     "https://api.cloudflare.com/client/v4",
	"typesafe":       "https://api.typesafe.ai",
	"minimax":        "https://api.minimax.io",
	"byteplus":       "https://ark.ap-southeast.bytepluses.com",
	"machgen":        "https://api.machgen.ai",
	"baseten":        "https://inference.baseten.co/v1",
	"kimchi":         "https://llm.kimchi.dev/openai",
	"soniox":         "https://api.soniox.com",
}

var providerPresetLabels = map[string]string{
	"openai":         "OpenAI",
	"azure":          "Azure",
	"anthropic":      "Anthropic",
	"bedrock":        "Amazon Bedrock",
	"bedrock_mantle": "Bedrock Mantle",
	"sagemaker":      "Amazon SageMaker",
	"cohere":         "Cohere",
	"vertex":         "Google Vertex",
	"mistral":        "Mistral",
	"ollama":         "Ollama",
	"opencode-go":    "OpenCode Go",
	"opencode-zen":   "OpenCode Zen",
	"groq":           "Groq",
	"sgl":            "SGLang",
	"parasail":       "Parasail",
	"perplexity":     "Perplexity",
	"cerebras":       "Cerebras",
	"deepseek":       "DeepSeek",
	"gemini":         "Google Gemini",
	"openrouter":     "OpenRouter",
	"elevenlabs":     "ElevenLabs",
	"huggingface":    "Hugging Face",
	"nebius":         "Nebius",
	"xai":            "xAI",
	"replicate":      "Replicate",
	"vllm":           "vLLM",
	"runway":         "Runway",
	"runware":        "Runware",
	"fireworks":      "Fireworks",
	"sarvam":         "Sarvam",
	"wafer":          "Wafer",
	"github-copilot": "GitHub Copilot",
	"databricks":     "Databricks",
	"cloudflare":     "Cloudflare",
	"typesafe":       "Typesafe",
	"minimax":        "MiniMax",
	"byteplus":       "BytePlus",
	"machgen":        "MachGen",
	"baseten":        "Baseten",
	"kimchi":         "Kimchi",
	"soniox":         "Soniox",
}

func providerPresetCatalog() []providerPreset {
	out := make([]providerPreset, 0, len(schemas.StandardProviders))
	for _, p := range schemas.StandardProviders {
		id := string(p)
		label := providerPresetLabels[id]
		if label == "" {
			label = humanizeProviderID(id)
		}
		out = append(out, providerPreset{ID: id, Label: label, BaseURL: providerPresetBaseURLs[id]})
	}
	return out
}

func humanizeProviderID(id string) string {
	parts := strings.FieldsFunc(id, func(r rune) bool { return r == '-' || r == '_' })
	for i, part := range parts {
		if part == "" {
			continue
		}
		runes := []rune(part)
		runes[0] = unicode.ToUpper(runes[0])
		parts[i] = string(runes)
	}
	return strings.Join(parts, " ")
}

func (s *Server) listProviderPresets(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, providerPresetCatalog())
}
