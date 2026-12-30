package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"os"
	"slices"
	"time"

	"github.com/MartinNevlaha/stratus-v2/roles"
)

// tableFetchTimeout bounds the roles lookup of initialize: Claude Code waits for it.
const tableFetchTimeout = time.Second

type RuntimeOptions struct{ Runtime string }

// RegisterToolsForRuntime registers the tool set of a runtime. A Codex or OpenCode
// session only sends and receives messages: it gets the comms tools and nothing else.
func RegisterToolsForRuntime(s *Server, base string, h *http.Client, opts RuntimeOptions) {
	mappers := map[string]sessionMapper{"codex": codexSession, "opencode": opencodeSession}
	if mapSession, ok := mappers[opts.Runtime]; ok {
		registerCommsTools(s, base, h, mapSession)
		s.SetInstructions(func() string { return commsInstructions })
		return
	}
	registerClaudeCodeTools(s, base, h)
	client := &apiClient{base: base, http: h}
	s.SetInstructions(func() string {
		return Instructions(os.Getenv("STRATUS_ROLE"), effectiveTable(client))
	})
}

// registerClaudeCodeTools registers the tools a Claude Code session gets: the Stratus tools
// and the comms tools.
func registerClaudeCodeTools(s *Server, base string, h *http.Client) {
	RegisterTools(s, base, h)
	registerCommsTools(s, base, h, identitySession)
}

// ToolNames returns the sorted names of the tools the server registers for Claude Code.
func ToolNames() []string {
	s := &Server{tools: make(map[string]Tool)}
	registerClaudeCodeTools(s, "", nil)
	names := make([]string, 0, len(s.tools))
	for name := range s.tools {
		names = append(names, name)
	}
	slices.Sort(names)
	return names
}

// effectiveTable reads the roles table the API runs the role agents with: the table alone
// (catalog=0), because the catalog may take seconds. Any failure gives the default table.
func effectiveTable(c *apiClient) roles.Table {
	ctx, cancel := context.WithTimeout(context.Background(), tableFetchTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.base+"/api/roles?catalog=0", nil)
	if err != nil {
		return roles.Default()
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return roles.Default()
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return roles.Default()
	}
	var out struct {
		Table roles.Table `json:"table"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return roles.Default()
	}
	return out.Table
}
func (c *apiClient) patch(path string, body any) (any, error) {
	b, e := json.Marshal(body)
	if e != nil {
		return nil, e
	}
	r, e := http.NewRequest("PATCH", c.base+path, bytes.NewReader(b))
	if e != nil {
		return nil, e
	}
	r.Header.Set("Content-Type", "application/json")
	res, e := c.http.Do(r)
	if e != nil {
		return nil, e
	}
	defer res.Body.Close()
	return c.decodeResponse(res, "PATCH", path)
}
