package server

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"

	"github.com/aaronburt/j3/internal/agent"
	"github.com/aaronburt/j3/internal/ipc"
)

const (
	maxRunCodeBytes = 32 << 10
	runTimeoutSec   = 30
)

type runRequest struct {
	Lang string `json:"lang"`
	Code string `json:"code"`
}

type runResponse struct {
	Output    string `json:"output"`
	ExitCode  int    `json:"exit_code"`
	Truncated bool   `json:"truncated,omitempty"`
	Error     string `json:"error,omitempty"`
}

// runCommand maps a code-block language to a command that reads the program
// from $JAMMY_CODE, so the code is never interpolated into the shell string.
func runCommand(lang string) (string, bool) {
	switch strings.ToLower(lang) {
	case "python", "py", "python3":
		return `python3 -c "$JAMMY_CODE"`, true
	case "bash", "sh", "shell":
		return `bash -c "$JAMMY_CODE"`, true
	}
	return "", false
}

// runCode runs a code block from the chat inside the untrusted workspace
// container, on explicit user request (the UI's Run button).
func (s *Server) runCode(w http.ResponseWriter, r *http.Request) {
	if s.Agent == nil || s.Agent.Workspace == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "workspace not available"})
		return
	}
	var req runRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxRunCodeBytes+4<<10)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	command, ok := runCommand(req.Lang)
	if !ok {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": fmt.Sprintf("cannot run %q code blocks", req.Lang)})
		return
	}
	if strings.TrimSpace(req.Code) == "" || len(req.Code) > maxRunCodeBytes || strings.ContainsRune(req.Code, 0) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "code is empty, too large, or contains NUL"})
		return
	}
	var out strings.Builder
	final, err := s.Agent.Workspace.ExecStream(r.Context(), ipc.ExecRequest{
		Command:    command,
		Env:        map[string]string{"JAMMY_CODE": req.Code},
		TimeoutSec: runTimeoutSec,
	}, func(c ipc.ExecChunk) { out.WriteString(c.Data) })
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
		return
	}
	out.WriteString(final.Data)
	resp := runResponse{Output: agent.Truncate(out.String()), Truncated: final.Truncated}
	if final.Stream == ipc.StreamError {
		resp.Error = final.Data
		resp.ExitCode = -1
	} else if final.ExitCode != nil {
		resp.ExitCode = *final.ExitCode
	}
	writeJSON(w, http.StatusOK, resp)
}
