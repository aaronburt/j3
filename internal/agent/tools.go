package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/maximhq/bifrost/core/schemas"

	"github.com/aaronburt/j3/internal/execclient"
	"github.com/aaronburt/j3/internal/ipc"
)

const (
	headBytes = 6 << 10
	tailBytes = 10 << 10
)

type Workspace interface {
	ExecStream(ctx context.Context, req ipc.ExecRequest, onChunk func(ipc.ExecChunk)) (ipc.ExecChunk, error)
	FileRead(ctx context.Context, req ipc.FileReadRequest) (ipc.FileReadResponse, error)
	FileReadBytes(ctx context.Context, req ipc.FileReadBytesRequest) ([]byte, error)
	FileWrite(ctx context.Context, req ipc.FileWriteRequest) error
	FilePatch(ctx context.Context, req ipc.FilePatchRequest) error
	FileSearch(ctx context.Context, req ipc.FileSearchRequest) (ipc.FileSearchResponse, error)
}

var _ Workspace = (*execclient.Client)(nil)

type tool struct {
	def schemas.ChatTool
	run func(ctx context.Context, a *Agent, args json.RawMessage, cwd string) (string, error)
}

func Truncate(s string) string {
	return truncateEnds(s, headBytes, tailBytes)
}

// truncateEnds keeps the first head and last tail bytes of s.
func truncateEnds(s string, head, tail int) string {
	if len(s) <= head+tail {
		return s
	}
	omitted := len(s) - head - tail
	return s[:head] + fmt.Sprintf("\n… %d bytes omitted …\n", omitted) + s[len(s)-tail:]
}

func def(name, desc string, required []string, props ...schemas.Pair) schemas.ChatTool {
	return schemas.ChatTool{Type: schemas.ChatToolTypeFunction, Function: &schemas.ChatToolFunction{
		Name:        name,
		Description: &desc,
		Parameters: &schemas.ToolFunctionParameters{
			Type:       "object",
			Properties: schemas.NewOrderedMapFromPairs(props...),
			Required:   required,
		},
	}}
}

func str(desc string) map[string]any { return map[string]any{"type": "string", "description": desc} }
func integer(desc string) map[string]any {
	return map[string]any{"type": "integer", "description": desc}
}

var toolTable = map[string]tool{
	"shell_exec": {
		def: def("shell_exec", "Run a bash command in the sandboxed workspace, as an unprivileged user, and return its output and exit code. You can write in /workspace (kept), your home folder (cleared by updates) and /tmp; use apt_install for system packages. Where the work allows, make one call per simple command instead of chaining them; you can send several calls in one reply and they run in order. A single ls, cat, head, tail, wc, pwd, echo, printf, whoami, uname or date with plain relative paths, and no quotes, globs, pipes, redirects or variables, runs without an approval check.", []string{"command"},
			schemas.KV("command", str("Command to run with bash -lc")),
			schemas.KV("timeout_sec", integer("Timeout in seconds, default 120, max 1800"))),
		run: shellExec,
	},
	"file_read": {
		def: def("file_read", "Read a text file from the workspace, optionally a line range (1-based, inclusive).", []string{"path"},
			schemas.KV("path", str("File path")),
			schemas.KV("start_line", integer("First line")),
			schemas.KV("end_line", integer("Last line"))),
		run: fileRead,
	},
	"file_write": {
		def: def("file_write", "Write a file in the workspace, replacing it if it exists. Parent directories are created.", []string{"path", "content"},
			schemas.KV("path", str("File path")),
			schemas.KV("content", str("Full file content"))),
		run: fileWrite,
	},
	"file_patch": {
		def: def("file_patch", "Replace one exact, unique occurrence of old_text in a file with new_text.", []string{"path", "old_text", "new_text"},
			schemas.KV("path", str("File path")),
			schemas.KV("old_text", str("Exact text to replace; must match once")),
			schemas.KV("new_text", str("Replacement text"))),
		run: filePatch,
	},
	"file_search": {
		def: def("file_search", "Search file contents in the workspace with a ripgrep pattern.", []string{"pattern"},
			schemas.KV("pattern", str("Regular expression")),
			schemas.KV("path", str("Directory or file to search")),
			schemas.KV("glob", str("Glob filter such as *.go")),
			schemas.KV("max_results", integer("Maximum matches"))),
		run: fileSearch,
	},
	"memory_read": {
		def: def("memory_read", "Read one memory topic, or MEMORY.md when no topic is given. Your memory lasts across chats: MEMORY.md is always in your instructions, and topics are listed there by name and description only.", nil,
			schemas.KV("topic", str("Topic name; leave out for MEMORY.md"))),
		run: memoryRead,
	},
	"memory_append": {
		def: def("memory_append", "Add to your memory, which lasts across chats. Give a topic for details about one subject (a project, a trip, a hobby, a device): it is created if new, and read only when needed. Leave topic out only for the few short facts and preferences that matter in nearly every chat; those go in MEMORY.md, which is small. Use an existing topic when one fits.", []string{"text"},
			schemas.KV("text", str("Text to add")),
			schemas.KV("topic", str("Topic name: lowercase letters, digits and hyphens. Leave out for MEMORY.md")),
			schemas.KV("description", str("One line saying what the topic holds, up to 200 characters. Required for a new topic; on an existing one it replaces the description"))),
		run: memoryAppend,
	},
	"memory_replace": {
		def: def("memory_replace", "Replace one exact, unique occurrence of old_text in a memory topic, or in MEMORY.md when no topic is given, with new_text. Use it when a remembered fact changes, instead of adding a second version.", []string{"old_text", "new_text"},
			schemas.KV("old_text", str("Exact text to replace; must match once")),
			schemas.KV("new_text", str("Replacement text; empty removes it")),
			schemas.KV("topic", str("Topic name; leave out for MEMORY.md"))),
		run: memoryReplace,
	},
	"memory_move": {
		def: def("memory_move", "Move one exact, unique piece of text out of MEMORY.md into a topic, to make room. Nothing is reworded or lost.", []string{"text", "topic"},
			schemas.KV("text", str("Exact text in MEMORY.md; can span lines")),
			schemas.KV("topic", str("Topic name: lowercase letters, digits and hyphens")),
			schemas.KV("description", str("One line saying what the topic holds, up to 200 characters; required for a new topic"))),
		run: memoryMove,
	},
	"skill_load": {
		def: def("skill_load", "Load a skill's full instructions by name.", []string{"name"},
			schemas.KV("name", str("Skill name"))),
		run: skillLoad,
	},
	"skill_save": {
		def: def("skill_save", "Create or update a skill with a name, short description and full Markdown body.", []string{"name", "description", "body"},
			schemas.KV("name", str("Skill name: lowercase letters, digits and hyphens")),
			schemas.KV("description", str("One-line description, up to 200 characters")),
			schemas.KV("body", str("Full skill instructions in Markdown"))),
		run: skillSave,
	},
	"session_search": {
		def: def("session_search", "Search message text across all sessions and return matching message snippets.", []string{"query"},
			schemas.KV("query", str("Phrase to search for")),
			schemas.KV("limit", integer("Maximum results, default 10, max 20"))),
		run: sessionSearch,
	},
	"web_search": {
		def: def("web_search", "Search the web and return result titles, URLs and snippets.", []string{"query"},
			schemas.KV("query", str("Search query")),
			schemas.KV("count", integer("Number of results, default 5, max 10"))),
		run: webSearch,
	},
	"web_fetch": {
		def: def("web_fetch", "Fetch a web page and return its readable text wrapped as untrusted web content.", []string{"url"},
			schemas.KV("url", str("Absolute http or https URL"))),
		run: webFetch,
	},
	"web_screenshot": {
		def: def("web_screenshot", "Capture a viewport screenshot of a web page and analyze it with the configured vision model.", []string{"url"},
			schemas.KV("url", str("Absolute http or https URL")),
			schemas.KV("prompt", str("Optional question or focus for inspecting the screenshot"))),
		run: webScreenshot,
	},
	"attach_file": {
		def: def("attach_file", "Attach a workspace file to your reply so the user sees it inline: images (png, jpeg, webp, gif) render as pictures and .html files render in a sandboxed frame (scripts allowed, no network). Use it for charts, screenshots and rendered reports instead of only giving a path.", []string{"path"},
			schemas.KV("path", str("Workspace file path (png, jpeg, webp, gif or html, max 10 MB)"))),
		run: attachFile,
	},
	"vision_analyze": {
		def: def("vision_analyze", "Analyze an image file in the workspace using the configured vision model.", []string{"path"},
			schemas.KV("path", str("Image file path in the workspace (png, jpeg, webp, gif)")),
			schemas.KV("prompt", str("Optional question or focus for inspecting the image"))),
		run: visionAnalyze,
	},
	"ocr_extract": {
		def: def("ocr_extract", "Extract text and Markdown layout from a PDF or image in the workspace using the configured OCR model.", []string{"path"},
			schemas.KV("path", str("PDF or image file path in the workspace (pdf, png, jpeg, webp, gif)"))),
		run: ocrExtract,
	},
	"audio_transcribe": {
		def: def("audio_transcribe", "Transcribe or listen to an audio file in the workspace using the configured audio input model.", []string{"path"},
			schemas.KV("path", str("Audio file path in the workspace (mp3, wav, ogg, m4a, mp4, webm, flac)")),
			schemas.KV("prompt", str("Optional transcription hint or question"))),
		run: audioTranscribe,
	},
	"audio_speak": {
		def: def("audio_speak", "Synthesize speech from text using the configured audio output model and save it as an MP3 file in the workspace.", []string{"text"},
			schemas.KV("text", str("Text to speak")),
			schemas.KV("path", str("Optional output file path in the workspace (defaults to /workspace/uploads/speech-<id>.mp3)")),
			schemas.KV("voice", str("Optional voice override"))),
		run: audioSpeak,
	},
	"mcp_list_resources": {
		def: def("mcp_list_resources", "List readable resources exposed by connected MCP servers.", nil),
		run: mcpListResources,
	},
	"mcp_read_resource": {
		def: def("mcp_read_resource", "Read a text resource from a connected MCP server by URI, wrapped as untrusted external data.", []string{"uri"},
			schemas.KV("uri", str("Resource URI returned by mcp_list_resources"))),
		run: mcpReadResource,
	},
}

var toolOrder = []string{
	"shell_exec", "file_read", "file_write", "file_patch", "file_search",
	"memory_read", "memory_append", "memory_replace", "memory_move", "skill_load", "skill_save",
	"session_search", "web_search", "web_fetch", "web_screenshot",
	"attach_file", "vision_analyze", "ocr_extract", "audio_transcribe", "audio_speak",
	"mcp_list_resources", "mcp_read_resource",
	"schedule_list", "schedule_create", "schedule_delete",
	"previous_report",
}

func (a *Agent) ToolDefs() []schemas.ChatTool {
	_, hasMCPRes := a.LLM.(MCPResourceToolset)
	out := make([]schemas.ChatTool, 0, len(toolOrder))
	for _, name := range toolOrder {
		if name == "web_search" && a.Search == nil {
			continue
		}
		if name == "web_fetch" && a.Fetch == nil {
			continue
		}
		if strings.HasPrefix(name, "browser_") && a.Browser == nil {
			continue
		}
		if name == "web_screenshot" && (a.Fetch == nil || !a.hasVision()) {
			continue
		}
		if name == "vision_analyze" && !a.hasVision() {
			continue
		}
		if name == "ocr_extract" && !a.hasOCR() {
			continue
		}
		if name == "audio_transcribe" && !a.hasAudioIn() {
			continue
		}
		if name == "audio_speak" && !a.hasAudioOut() {
			continue
		}
		if (name == "mcp_list_resources" || name == "mcp_read_resource") && (!hasMCPRes || !a.hasMCPServers()) {
			continue
		}
		if (name == "ssh_hosts" || name == "ssh_exec") && a.SSH == nil {
			continue
		}
		if _, ok := a.Workspace.(PackageInstaller); name == "apt_install" && !ok {
			continue
		}
		// previous_report is added per run, only when there is one to read.
		if name == "previous_report" {
			continue
		}
		if strings.HasPrefix(name, "schedule_") && a.Scheduler == nil {
			continue
		}
		out = append(out, toolTable[name].def)
	}
	return out
}

type MCPToolset interface {
	MCPTools(ctx context.Context) []schemas.ChatTool
	ExecuteMCPTool(ctx context.Context, name, arguments string) (string, error)
}

type MCPToolResolver interface {
	MCPServerForTool(ctx context.Context, name string) (string, bool)
}

func (a *Agent) toolDefs(ctx context.Context) []schemas.ChatTool {
	tools := a.ToolDefs()
	if mcp, ok := a.LLM.(MCPToolset); ok {
		tools = append(tools, mcp.MCPTools(ctx)...)
	}
	return tools
}

func (a *Agent) mcpToolServer(name string) (string, bool) {
	if a.Config == nil {
		return "", false
	}
	best := ""
	for _, s := range a.Config.Load().MCPServers {
		prefix := "mcp_" + s.Name + "_"
		if len(name) > len(prefix) && strings.HasPrefix(name, prefix) && len(s.Name) > len(best) {
			best = s.Name
		}
	}
	return best, best != ""
}

func (a *Agent) runMCPTool(ctx context.Context, name, arguments string) (string, bool) {
	mcp, ok := a.LLM.(MCPToolset)
	if !ok {
		return "", false
	}
	found := false
	for _, def := range mcp.MCPTools(ctx) {
		if def.Function != nil && def.Function.Name == name {
			found = true
			break
		}
	}
	if !found {
		return "", false
	}
	server, ok := "", false
	if resolver, has := a.LLM.(MCPToolResolver); has {
		server, ok = resolver.MCPServerForTool(ctx, name)
	}
	if !ok {
		server, ok = a.mcpToolServer(name)
	}
	if !ok {
		return "", false
	}
	out, err := mcp.ExecuteMCPTool(ctx, name, arguments)
	// Secrets are masked before truncating, which could otherwise split one.
	if err != nil {
		return "error: " + wrapUntrustedMCPOutput(server, redactSecrets(a.secrets(), err.Error())), true
	}
	return wrapUntrustedMCPOutput(server, redactSecrets(a.secrets(), out)), true
}

func (a *Agent) RunTool(ctx context.Context, name, arguments, cwd string) string {
	t, ok := toolTable[name]
	if !ok {
		if out, ok := a.runMCPTool(ctx, name, arguments); ok {
			return out
		}
		return "error: unknown tool " + name
	}
	out, err := t.run(ctx, a, json.RawMessage(arguments), cwd)
	secs := a.secrets()
	if err != nil {
		return "error: " + redactSecrets(secs, err.Error())
	}
	return redactSecrets(secs, out)
}

func shellExec(ctx context.Context, a *Agent, raw json.RawMessage, cwd string) (string, error) {
	var in struct {
		Command    string `json:"command"`
		TimeoutSec int    `json:"timeout_sec"`
	}
	if err := json.Unmarshal(raw, &in); err != nil {
		return "", err
	}
	// A basic command is approved without review, so it also runs without a shell.
	argv, _ := simpleCommand(in.Command)
	// So does an always allowed script, so a shell profile cannot swap the
	// program that reads it.
	if run, words, ok := a.shellScriptRun(ctx, in.Command, cwd); ok && a.Store != nil {
		if allowed, err := a.Store.IsScriptAllowed(ctx, run.hash); err == nil && allowed {
			argv = words
		}
	}
	var out strings.Builder
	final, err := a.Workspace.ExecStream(ctx, ipc.ExecRequest{Command: in.Command, Argv: argv, Cwd: cwd, TimeoutSec: in.TimeoutSec}, func(c ipc.ExecChunk) {
		out.WriteString(c.Data)
	})
	if err != nil {
		return "", err
	}
	out.WriteString(final.Data)
	text := Truncate(out.String())
	switch {
	case final.Stream == ipc.StreamError:
		text += "\n[" + final.Data + "]"
	case final.ExitCode != nil:
		text += fmt.Sprintf("\n[exit %d]", *final.ExitCode)
	}
	if final.Truncated {
		text += "\n[output truncated by workspace]"
	}
	if final.LogPath != "" {
		text += "\n[full log in workspace: " + final.LogPath + "]"
	}
	return text, nil
}

func fileRead(ctx context.Context, a *Agent, raw json.RawMessage, _ string) (string, error) {
	var req ipc.FileReadRequest
	if err := json.Unmarshal(raw, &req); err != nil {
		return "", err
	}
	resp, err := a.Workspace.FileRead(ctx, req)
	if err != nil {
		return "", err
	}
	if resp.IsBinary {
		return "binary file", nil
	}
	return Truncate(resp.Content) + fmt.Sprintf("\n[%d lines total]", resp.TotalLines), nil
}

func fileWrite(ctx context.Context, a *Agent, raw json.RawMessage, _ string) (string, error) {
	var req ipc.FileWriteRequest
	if err := json.Unmarshal(raw, &req); err != nil {
		return "", err
	}
	req.CreateDirs = true
	if err := a.Workspace.FileWrite(ctx, req); err != nil {
		return "", err
	}
	return fmt.Sprintf("wrote %d bytes to %s", len(req.Content), req.Path), nil
}

func filePatch(ctx context.Context, a *Agent, raw json.RawMessage, _ string) (string, error) {
	var req ipc.FilePatchRequest
	if err := json.Unmarshal(raw, &req); err != nil {
		return "", err
	}
	if err := a.Workspace.FilePatch(ctx, req); err != nil {
		return "", err
	}
	return "patched " + req.Path, nil
}

func fileSearch(ctx context.Context, a *Agent, raw json.RawMessage, _ string) (string, error) {
	var req ipc.FileSearchRequest
	if err := json.Unmarshal(raw, &req); err != nil {
		return "", err
	}
	resp, err := a.Workspace.FileSearch(ctx, req)
	if err != nil {
		return "", err
	}
	var b strings.Builder
	for _, m := range resp.Matches {
		fmt.Fprintf(&b, "%s:%d:%s\n", m.Path, m.Line, m.Text)
	}
	if b.Len() == 0 {
		return "no matches", nil
	}
	return Truncate(b.String()), nil
}
