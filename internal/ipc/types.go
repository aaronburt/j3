package ipc

import (
	"fmt"
	"regexp"
	"strings"
)

const (
	StreamStdout = "stdout"
	StreamStderr = "stderr"
	StreamExit   = "exit"
	StreamError  = "error"

	DefaultTimeoutSec = 120
	MaxTimeoutSec     = 1800
)

type ExecRequest struct {
	Command string `json:"command"`
	// Argv, when set, is run directly in place of Command: no shell, so no
	// profile, alias or function can change what the words mean.
	Argv       []string          `json:"argv,omitempty"`
	Cwd        string            `json:"cwd,omitempty"`
	Env        map[string]string `json:"env,omitempty"`
	TimeoutSec int               `json:"timeout_sec,omitempty"`
}

type ExecChunk struct {
	Stream    string `json:"stream"`
	Data      string `json:"data,omitempty"`
	ExitCode  *int   `json:"exit_code,omitempty"`
	Truncated bool   `json:"truncated,omitempty"`
	LogPath   string `json:"log_path,omitempty"`
}

type FileReadRequest struct {
	Path      string `json:"path"`
	StartLine int    `json:"start_line,omitempty"`
	EndLine   int    `json:"end_line,omitempty"`
}

type FileReadResponse struct {
	Content    string `json:"content"`
	TotalLines int    `json:"total_lines"`
	IsBinary   bool   `json:"is_binary"`
}

type FileReadBytesRequest struct {
	Path     string `json:"path"`
	MaxBytes int    `json:"max_bytes,omitempty"`
}

type FileWriteRequest struct {
	Path         string `json:"path"`
	Content      string `json:"content"`
	ContentBytes []byte `json:"content_bytes,omitempty"`
	CreateDirs   bool   `json:"create_dirs,omitempty"`
}

type FilePatchRequest struct {
	Path    string `json:"path"`
	OldText string `json:"old_text"`
	NewText string `json:"new_text"`
}

type FileSearchRequest struct {
	Pattern    string `json:"pattern"`
	Path       string `json:"path,omitempty"`
	Glob       string `json:"glob,omitempty"`
	MaxResults int    `json:"max_results,omitempty"`
}

type FileMatch struct {
	Path string `json:"path"`
	Line int    `json:"line"`
	Text string `json:"text"`
}

type FileSearchResponse struct {
	Matches []FileMatch `json:"matches"`
}

type HealthResponse struct {
	Status        string `json:"status"`
	UptimeSec     int64  `json:"uptime_sec"`
	DiskFreeBytes uint64 `json:"disk_free_bytes"`
	ActivePTYs    int    `json:"active_ptys"`
}

// MaxPackages is how many packages one install may name.
const MaxPackages = 20

var packageName = regexp.MustCompile(`^[a-z0-9][a-z0-9+.-]{1,99}$`)

// AptInstallRequest names packages for execd to install as root. It carries
// nothing else: no options, versions, paths or command.
type AptInstallRequest struct {
	Packages []string `json:"packages"`
}

// ValidPackages refuses anything but plain package names. apt-get reads a
// trailing "-" as "remove this one".
func ValidPackages(names []string) error {
	if len(names) == 0 || len(names) > MaxPackages {
		return fmt.Errorf("name 1 to %d packages", MaxPackages)
	}
	for _, n := range names {
		if !packageName.MatchString(n) || strings.HasSuffix(n, "-") {
			return fmt.Errorf("%q is not a package name", n)
		}
	}
	return nil
}

type ErrorResponse struct {
	Error string `json:"error"`
}
