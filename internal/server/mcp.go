package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/url"
	"regexp"

	"github.com/aaronburt/j3/internal/config"
	"github.com/aaronburt/j3/internal/llm"
)

type mcpControl interface {
	MCPStatuses(ctx context.Context) ([]llm.MCPClientStatus, error)
	RefreshMCPServer(ctx context.Context, name string) (int, error)
	ReconnectMCPServer(name string) error
	TestMCPServer(ctx context.Context, s config.MCPServer) (*llm.MCPTestResult, error)
}

func (s *Server) mcpControl() (mcpControl, bool) {
	if s.Agent == nil || s.Agent.LLM == nil {
		return nil, false
	}
	mc, ok := s.Agent.LLM.(mcpControl)
	return mc, ok
}

func (s *Server) listMCP(w http.ResponseWriter, _ *http.Request) {
	servers := s.Config.Load().MCPServers
	out := make([]mcpServerJSON, len(servers))
	for i, srv := range servers {
		out[i] = mcpServerJSON{Name: srv.Name, URL: srv.URL}
	}
	writeJSON(w, http.StatusOK, map[string]any{"servers": out})
}

func (s *Server) getMCPStatus(w http.ResponseWriter, r *http.Request) {
	mc, ok := s.mcpControl()
	if !ok {
		writeJSON(w, http.StatusOK, map[string]any{"servers": []llm.MCPClientStatus{}})
		return
	}
	statuses, err := mc.MCPStatuses(r.Context())
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
		return
	}
	if statuses == nil {
		statuses = []llm.MCPClientStatus{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"servers": statuses})
}

func (s *Server) testMCP(w http.ResponseWriter, r *http.Request) {
	var srv config.MCPServer
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&srv); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	if !mcpServerNameRE.MatchString(srv.Name) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "name must match ^[a-z0-9_]{1,32}$"})
		return
	}
	if err := validateMCPURL(srv.URL); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	for k, v := range srv.Headers {
		if !validHeaderName(k) || !validHeaderValue(v) {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid header"})
			return
		}
	}
	mc, ok := s.mcpControl()
	if !ok {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "MCP testing is not available"})
		return
	}
	res, err := mc.TestMCPServer(r.Context(), srv)
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) refreshMCP(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	if !mcpServerNameRE.MatchString(name) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid server name"})
		return
	}
	mc, ok := s.mcpControl()
	if !ok {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "MCP refresh is not available"})
		return
	}
	count, err := mc.RefreshMCPServer(r.Context(), name)
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"name": name, "tool_count": count})
}

func (s *Server) reconnectMCP(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	if !mcpServerNameRE.MatchString(name) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid server name"})
		return
	}
	mc, ok := s.mcpControl()
	if !ok {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "MCP reconnect is not available"})
		return
	}
	if err := mc.ReconnectMCPServer(name); err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"name": name, "status": "reconnected"})
}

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

// keepMCPHeaders restores headers that an update left out. Headers are never
// sent to a client, so a client changing the list cannot send them back. They
// stay only while the URL does, so a token never follows it to another host.
// An empty object clears them.
func keepMCPHeaders(next, old []config.MCPServer) {
	for i := range next {
		if next[i].Headers != nil {
			continue
		}
		for _, prev := range old {
			if prev.Name == next[i].Name && prev.URL == next[i].URL {
				next[i].Headers = maps.Clone(prev.Headers)
				break
			}
		}
	}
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
	keepMCPHeaders(next.MCPServers, old.MCPServers)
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
