package mcp

import (
	"bytes"
	"encoding/json"
	"net/http"
)

type RuntimeOptions struct{ Runtime string }

// RegisterToolsForRuntime registers the tool set of a runtime. A Codex session only
// sends and receives messages: it gets the comms tools and nothing else.
func RegisterToolsForRuntime(s *Server, base string, h *http.Client, opts RuntimeOptions) {
	if opts.Runtime == "codex" {
		registerCommsTools(s, base, h, codexSession)
		s.instructions = commsInstructions
		return
	}
	RegisterTools(s, base, h)
	registerCommsTools(s, base, h, identitySession)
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
