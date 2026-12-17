# Bifrost notes (Phase 0)

Pinned: `github.com/maximhq/bifrost/core v1.20.0` (latest at 2026-12-17). Needs Go `1.27.4`.

## Status

| Check | Status |
|---|---|
| Spike compiles against v1.20.0 | verified |
| `Init` with custom `Account`, OpenCode Go provider | verified (a dummy key reaches `https://opencode.ai/zen/go/v1` and gets a 401 `Invalid credential`) |
| Idle RSS after `Init` | verified: **32.5 MB** (Go 1.27.4, linux/amd64, MCP enabled, one provider; no traffic yet) |
| Streaming call, MCP tool call, cost read against a live model | **NOT YET RUN**: `OPENCODE_API_KEY` was not in this session's environment. Run `OPENCODE_API_KEY=... SPIKE_MODEL=<id> go run ./cmd/spike` and paste the output below. |
| `golang:1.27`, `ubuntu:26.04`, `debian:13-slim` exist on Docker Hub | verified (HTTP 200 on the tag pages) |

## Gotchas

- **Needs a `replace` in our `go.mod`.** core's own `go.mod` replaces `github.com/mark3labs/mcp-go` with the fork `github.com/maximhq/mcp-go@v0.0.0-20261201222051-03f9d89f8289`. Replaces in a dependency are ignored, so without copying it the `mcp` package fails to compile (`undefined: client.WithRequestClientCapabilities`). It is already in our `go.mod`; re-check it on every Bifrost bump.
- The build pulls in a large dependency tree (spike binary is 64 MB unstripped).
- **Cost needs a catalog.** `ctx.CalculateCost(resp)` returns 0 unless `BifrostConfig.ModelCatalog` is set. The real catalog is the separate module `github.com/maximhq/bifrost/framework` (`modelcatalog`); the spike uses a 20-line stub with fake rates just to prove the path. Decision for Phase 2: write a small `ModelInfoProvider` of our own with OpenCode Go prices, or take the framework module. OpenCode Go is a subscription, so a flat estimate may be enough.

## Real symbol names (package `bifrost` = `core`, `schemas` = `core/schemas`)

| Plan said | Real |
|---|---|
| init | `bifrost.Init(ctx, schemas.BifrostConfig{...}) (*Bifrost, error)`; `client.Shutdown()` |
| Account | `schemas.Account`: `GetConfiguredProviders()`, `GetKeysForProvider(ctx, provider)`, `GetConfigForProvider(provider)` |
| Key | `schemas.Key{ID, Name, Value: *schemas.NewSecretVar(s), Models: schemas.WhiteList{"*"}, Weight}` |
| provider | `schemas.OpencodeGo` (`"opencode-go"`, base `https://opencode.ai/zen/go`), also `schemas.OpencodeZen` |
| chat | `client.ChatCompletionRequest(ctx *schemas.BifrostContext, *schemas.BifrostChatRequest)` returns `(*BifrostChatResponse, *BifrostError)`. Note `*BifrostError`, not `error`. |
| stream | `client.ChatCompletionStreamRequest(...)` returns `(chan *schemas.BifrostStreamChunk, *BifrostError)`. Chunk embeds `*BifrostChatResponse` and `*BifrostError`; check `.BifrostError` per chunk. Text is `Choices[i].ChatStreamResponseChoice.Delta.Content`. |
| context | `schemas.NewBifrostContextWithTimeout(parent, d)` returns `(*BifrostContext, cancel)` |
| messages | `schemas.ChatMessage{Role: schemas.ChatMessageRoleUser, Content: &schemas.ChatMessageContent{ContentStr: &s}}` |
| `ExecuteChatMCPTool` | exists: `client.ExecuteChatMCPTool(ctx, *schemas.ChatAssistantMessageToolCall) (*schemas.ChatMessage, *BifrostError)` |
| in-process tool | `client.RegisterMCPTool(name, desc, func(args any) (string, error), schemas.ChatTool)`; requires `MCPConfig: &schemas.MCPConfig{}` in `Init`. Tool is exposed to the model as `bifrostInternal-<name>` (per Bifrost's own tests; to be confirmed live). |
| external MCP | `client.AddMCPClient(ctx, *schemas.MCPClientConfig)` (HTTP, SSE, STDIO, InProcess); also `RemoveMCPClient`, `ReconnectMCPClient`, `GetMCPClients` |
| auto-exec tools | tools are not auto-executed by default; set `ToolsToAutoExecute` on the client's `ExecutionConfig`, or run the loop yourself with `ExecuteChatMCPTool` (the spike does the latter) |
| `PostLLMHook` | exists on `schemas.LLMPlugin` (with `GetName`, `Cleanup`, `PreRequestHook`, `PreLLMHook`): `PostLLMHook(ctx, *BifrostResponse, *BifrostError) (*BifrostResponse, *BifrostError, error)`. For streams it runs per chunk; usage is only on the last. |
| `CalculateCostBreakdown` | it is a method on the context: `ctx.CalculateCost(resp) float64` and `ctx.CalculateCostBreakdown(resp) *schemas.BifrostCost` (`InputCost`, `OutputCost`, `TotalCost`). Needs `BifrostConfig.ModelCatalog` (see Gotchas). |
| usage | `resp.Usage` (`*BifrostLLMUsage`: `PromptTokens`, `CompletionTokens`, `TotalTokens`) |

Everything above was read from the v1.20.0 source and compiled; the rows marked "to be confirmed live" and the live-call behaviour are not yet observed.

## Live run output

_Pending: paste the output of `cmd/spike` here once `OPENCODE_API_KEY` is available._
