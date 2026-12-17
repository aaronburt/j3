package server

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"

	"github.com/aaronburt/j3/internal/config"
)

const maxMCPServers = 8

var mcpServerNameRE = regexp.MustCompile(`^[a-z0-9_]{1,32}$`)

type mcpUpdate struct {
	Servers    *[]config.MCPServer `json:"servers"`
	MCPServers *[]config.MCPServer `json:"mcp_servers"`
}

type mcpServerJSON struct {
	Name string `json:"name"`
	URL  string `json:"url"`
}

func validateMCPURL(raw string) error {
	if raw == "" {
		return errors.New("url is required")
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return errors.New("url must be an http(s) URL")
	}
	if u.User != nil {
		return errors.New("url must not include credentials")
	}
	return nil
}

func validHeaderName(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') {
			continue
		}
		switch c {
		case '!', '#', '$', '%', '&', '\'', '*', '+', '-', '.', '^', '_', '`', '|', '~':
		default:
			return false
		}
	}
	return true
}

func validHeaderValue(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] == '\r' || s[i] == '\n' || s[i] == 0 {
			return false
		}
	}
	return true
}

func validateMCPServers(servers []config.MCPServer) error {
	if len(servers) > maxMCPServers {
		return fmt.Errorf("at most %d MCP servers are allowed", maxMCPServers)
	}
	seen := make(map[string]bool, len(servers))
	for i, s := range servers {
		if !mcpServerNameRE.MatchString(s.Name) {
			return fmt.Errorf("mcp server %d: name must match ^[a-z0-9_]{1,32}$", i)
		}
		if seen[s.Name] {
			return fmt.Errorf("duplicate MCP server name %q", s.Name)
		}
		seen[s.Name] = true
		if err := validateMCPURL(s.URL); err != nil {
			return fmt.Errorf("mcp server %q: %w", s.Name, err)
		}
		for k, v := range s.Headers {
			if !validHeaderName(k) {
				return fmt.Errorf("mcp server %q: invalid header name %q", s.Name, k)
			}
			if !validHeaderValue(v) {
				return fmt.Errorf("mcp server %q: invalid value for header %q", s.Name, k)
			}
		}
	}
	return nil
}

func cloneMCPServers(servers []config.MCPServer) []config.MCPServer {
	if servers == nil {
		return nil
	}
	out := make([]config.MCPServer, len(servers))
	for i, s := range servers {
		out[i] = config.MCPServer{Name: s.Name, URL: s.URL}
		if s.Headers != nil {
			headers := make(map[string]string, len(s.Headers))
			for k, v := range s.Headers {
				headers[k] = v
			}
			out[i].Headers = headers
		}
	}
	return out
}

func (s *Server) putMCP(w http.ResponseWriter, r *http.Request) {
	var req mcpUpdate
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	var servers []config.MCPServer
	switch {
	case req.Servers != nil && req.MCPServers != nil:
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "specify servers once"})
		return
	case req.Servers != nil:
		servers = *req.Servers
	case req.MCPServers != nil:
		servers = *req.MCPServers
	default:
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "servers is required"})
		return
	}
	if err := validateMCPServers(servers); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	s.settingsMu.Lock()
	defer s.settingsMu.Unlock()
	old := s.Config.Load()
	next := cloneRuntime(old)
	next.MCPServers = cloneMCPServers(servers)
	if s.Cipher != nil && s.Store != nil {
		if err := config.Save(r.Context(), s.Store, s.Cipher, next); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
	}
	s.Config.Store(next)
	out := make([]mcpServerJSON, len(next.MCPServers))
	for i, srv := range next.MCPServers {
		out[i] = mcpServerJSON{Name: srv.Name, URL: srv.URL}
	}
	writeJSON(w, http.StatusOK, map[string]any{"servers": out})
}
