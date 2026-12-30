package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	neturl "net/url"
	"strconv"
	"strings"
	"time"
)

// RegisterTools registers Stratus MCP tools on the server.
func RegisterTools(s *Server, apiBase string, httpClient *http.Client) {
	if httpClient == nil {
		httpClient = http.DefaultClient
	}
	client := &apiClient{base: apiBase, http: httpClient}

	s.Register(Tool{
		Name:        "search",
		ReadOnly:    true,
		Description: "Search memory events using full-text search. Returns a compact index (id, type, title, short snippet, tags; ~50-100 tokens/result), not full text. Use get_observations with the IDs for full details.",
		InputSchema: obj(
			req("query", "string", "Full-text search query"),
			opt("limit", "integer", "Max results (default: 20)"),
			opt("type", "string", "Filter by type (discovery, decision, bugfix, feature, etc.)"),
			opt("scope", "string", "Filter by scope (repo, global, user)"),
			opt("project", "string", "Filter by project name"),
			opt("date_start", "string", "ISO 8601 start date"),
			opt("date_end", "string", "ISO 8601 end date"),
			opt("offset", "integer", "Pagination offset"),
		),
		Handler: func(args map[string]any) (any, error) {
			params := neturl.Values{"compact": {"true"}}
			if q, ok := args["query"].(string); ok {
				params.Set("q", q)
			}
			for _, k := range []string{"type", "scope", "project", "date_start", "date_end"} {
				if v, ok := args[k].(string); ok && v != "" {
					params.Set(k, v)
				}
			}
			if n := intArg(args, "limit", 0); n > 0 {
				params.Set("limit", fmt.Sprintf("%d", n))
			}
			if n := intArg(args, "offset", 0); n > 0 {
				params.Set("offset", fmt.Sprintf("%d", n))
			}
			return client.get("/api/events/search", params)
		},
	})

	s.Register(Tool{
		Name:        "timeline",
		ReadOnly:    true,
		Description: "Get chronological context around a memory event ID.",
		InputSchema: obj(
			opt("anchor_id", "integer", "Memory event ID to center on"),
			opt("query", "string", "Find best match by query, then show timeline"),
			opt("depth_before", "integer", "Events before anchor (default: 10)"),
			opt("depth_after", "integer", "Events after anchor (default: 10)"),
		),
		Handler: func(args map[string]any) (any, error) {
			anchorID := intArg(args, "anchor_id", 0)
			// If query provided, search for anchor first
			if anchorID == 0 {
				q, _ := args["query"].(string)
				if q == "" {
					return nil, fmt.Errorf("anchor_id or query is required")
				}
				p := neturl.Values{"q": {q}, "limit": {"1"}}
				results, err := client.get("/api/events/search", p)
				if err != nil {
					return nil, err
				}
				if m, ok := results.(map[string]any); ok {
					if items, ok := m["results"].([]any); ok && len(items) > 0 {
						if item, ok := items[0].(map[string]any); ok {
							if id, ok := item["id"].(float64); ok {
								anchorID = int(id)
							}
						}
					}
				}
			}
			if anchorID == 0 {
				return nil, fmt.Errorf("no event found for query")
			}
			params := neturl.Values{
				"before": {fmt.Sprintf("%d", intArg(args, "depth_before", 10))},
				"after":  {fmt.Sprintf("%d", intArg(args, "depth_after", 10))},
			}
			return client.get(fmt.Sprintf("/api/events/%d/timeline", anchorID), params)
		},
	})

	s.Register(Tool{
		Name:        "get_observations",
		ReadOnly:    true,
		Description: "Fetch full details for memory event IDs. ALWAYS batch for 2+ items.",
		InputSchema: obj(
			req("ids", "array", "Array of memory event IDs to fetch"),
		),
		Handler: func(args map[string]any) (any, error) {
			return client.post("/api/events/batch", args)
		},
	})

	s.Register(Tool{
		Name:        "save_memory",
		Description: "Save a memory for future search. Use for important discoveries, decisions, patterns.",
		InputSchema: obj(
			req("text", "string", "Content to remember"),
			opt("title", "string", "Short title"),
			opt("type", "string", "Type: discovery|decision|bugfix|feature|refactor|etc."),
			opt("tags", "array", "Tags for categorization"),
			opt("actor", "string", "Who created this: user|agent|hook|system"),
			opt("scope", "string", "Scope: repo|global|user"),
			opt("importance", "number", "0.0-1.0 importance score"),
			opt("refs", "object", "References to other resources"),
			opt("ttl", "string", "ISO 8601 expiration date"),
			opt("dedupe_key", "string", "Unique key to prevent duplicate saves"),
			opt("project", "string", "Project name"),
		),
		Handler: func(args map[string]any) (any, error) {
			return client.post("/api/events", convertMemoryArgs(args))
		},
	})

	s.Register(Tool{
		Name:        "retrieve",
		ReadOnly:    true,
		Description: "Semantic search across code (Vexor), governance docs, and wiki knowledge pages. Auto-routes by query type.",
		InputSchema: obj(
			req("query", "string", "Search query for code, governance docs, or wiki knowledge"),
			opt("corpus", "string", "Force search corpus: 'code', 'governance', or 'wiki'. Omit for auto-routing across all sources."),
			opt("top_k", "integer", "Max results (default: 10)"),
		),
		Handler: func(args map[string]any) (any, error) {
			params := neturl.Values{}
			if q, ok := args["query"].(string); ok {
				params.Set("q", q)
			}
			if corpus, ok := args["corpus"].(string); ok && corpus != "" {
				params.Set("corpus", corpus)
			}
			if topK := intArg(args, "top_k", 0); topK > 0 {
				params.Set("top_k", fmt.Sprintf("%d", topK))
			}
			return client.get("/api/retrieve", params)
		},
	})

	s.Register(Tool{
		Name:        "index_status",
		ReadOnly:    true,
		Description: "Check index freshness and backend availability.",
		InputSchema: obj(),
		Handler: func(args map[string]any) (any, error) {
			return client.get("/api/retrieve/status", nil)
		},
	})

	// --- Flow tools ---

	s.Register(Tool{
		Name: "flow_start",
		Description: "Start a flow for a larger change done with Superpowers skills. `steps` are any of clarify, diagnose, plan, implement, finish, in the order they will run; `reason` says why you chose them. " +
			"Small changes need no flow. Stratus follows the rest from the skills you run and the files they write.",
		InputSchema: obj(
			req("title", "string", "Short title of the change"),
			req("steps", "array", "Steps in the order they will run, from: clarify, diagnose, plan, implement, finish"),
			req("reason", "string", "Why these steps"),
			req("session_id", "string", "The session_id from the \"Stratus comms\" context line"),
		),
		Handler: func(args map[string]any) (any, error) {
			return client.post("/api/flows", args)
		},
	})

	s.Register(Tool{
		Name: "flow_steps",
		Description: "Change the steps of a running flow. `steps` are any of clarify, diagnose, plan, implement, finish, in the order they will run; `reason` says why they changed. " +
			"Stratus follows the rest from the skills you run and the files they write.",
		InputSchema: obj(
			req("flow_id", "string", "ID of the flow, as flow_start returned it"),
			req("steps", "array", "The new steps in the order they will run, from: clarify, diagnose, plan, implement, finish"),
			req("reason", "string", "Why the steps change"),
		),
		Handler: func(args map[string]any) (any, error) {
			id, _ := args["flow_id"].(string)
			if id == "" {
				return nil, fmt.Errorf("flow_id is required")
			}
			return client.put(fmt.Sprintf("/api/flows/%s/steps", neturl.PathEscape(id)), map[string]any{
				"steps":  args["steps"],
				"reason": args["reason"],
			})
		},
	})

	s.Register(Tool{
		Name: "flow_approve",
		Description: "Ask the user to approve the flow's plan before implementation starts. Claude Code shows the user a permission prompt for this call and runs it only after the user agrees; Stratus then records the approval. " +
			"Call it once the plan is written and before implementing, with a one-sentence summary of what the plan does and how many tasks it has. If the user declines, talk the plan over with them and call it again. " +
			"Pass flow_id when you know it; otherwise pass session_id from the Stratus comms line and Stratus approves this session's running flow. " +
			"Without coordinator you carry out the approved plan yourself with superpowers:subagent-driven-development.",
		InputSchema: obj(
			opt("flow_id", "string", "ID of the flow, as flow_start returned it"),
			opt("session_id", "string", "The session_id from the \"Stratus comms\" context line; used when flow_id is not given"),
			req("summary", "string", "One sentence on what the plan does and how many tasks it has"),
			opt("plan_path", "string", "Absolute path of the plan file in docs/superpowers/plans/; pass it every time, so Stratus reads the plan however it was written"),
			opt("coordinator", "boolean", "true only when the user asked for the Koordinátor to carry out the plan in its own tab; without it you carry out the approved plan yourself"),
		),
		Meta: map[string]any{"anthropic/requiresUserInteraction": true},
		Handler: func(args map[string]any) (any, error) {
			id, _ := args["flow_id"].(string)
			if id == "" {
				sessionID, _ := args["session_id"].(string)
				if sessionID == "" {
					return nil, fmt.Errorf("flow_id or session_id is required")
				}
				var err error
				if id, err = runningFlowOfSession(client, sessionID); err != nil {
					return nil, err
				}
			}
			body := map[string]any{"summary": args["summary"]}
			if p, _ := args["plan_path"].(string); p != "" {
				body["plan_path"] = p
			}
			if args["coordinator"] == true {
				body["coordinator"] = true
			}
			res, err := client.post(fmt.Sprintf("/api/flows/%s/approve", neturl.PathEscape(id)), body)
			if err != nil {
				return nil, err
			}
			return approvalText(res), nil
		},
	})

	s.Register(Tool{
		Name:     "agents_status",
		ReadOnly: true,
		Description: "State of the agents of this session's flow or workflow, one line per agent: its role, what it works on, how long it runs, its last step and the id SendMessage needs. " +
			"Use it when the user asks what the agents are doing.",
		InputSchema: obj(
			req("session_id", "string", "The session_id from the \"Stratus comms\" context line"),
		),
		Handler: func(args map[string]any) (any, error) {
			sessionID, _ := args["session_id"].(string)
			if sessionID == "" {
				return nil, fmt.Errorf("session_id is required")
			}
			res, err := client.get("/api/workflow-agents", neturl.Values{"session_id": {sessionID}})
			if err != nil {
				return nil, fmt.Errorf("list agents of session: %w", err)
			}
			return agentsStatusText(res, time.Now()), nil
		},
	})

	s.Register(Tool{
		Name:        "get_workflow",
		ReadOnly:    true,
		Description: "Get current workflow state including phase, tasks, and delegation history.",
		InputSchema: obj(
			req("workflow_id", "string", "Workflow ID"),
		),
		Handler: func(args map[string]any) (any, error) {
			id, _ := args["workflow_id"].(string)
			if id == "" {
				return nil, fmt.Errorf("workflow_id is required")
			}
			return client.get(fmt.Sprintf("/api/workflows/%s", id), nil)
		},
	})

	s.Register(Tool{
		Name:        "list_workflows",
		ReadOnly:    true,
		Description: "List all active workflows.",
		InputSchema: obj(),
		Handler: func(args map[string]any) (any, error) {
			return client.get("/api/dashboard/state", nil)
		},
	})

	// --- Wiki tools ---

	s.Register(Tool{
		Name:        "wiki_search",
		ReadOnly:    true,
		Description: "Search knowledge wiki pages using full-text search.",
		InputSchema: obj(
			req("query", "string", "Search query"),
			opt("type", "string", "Filter by page type (summary, entity, concept, answer, index)"),
			opt("limit", "integer", "Max results (default: 20)"),
		),
		Handler: func(args map[string]any) (any, error) {
			params := neturl.Values{}
			if q, ok := args["query"].(string); ok && q != "" {
				params.Set("q", q)
			}
			if t, ok := args["type"].(string); ok && t != "" {
				params.Set("type", t)
			}
			if n := intArg(args, "limit", 0); n > 0 {
				params.Set("limit", fmt.Sprintf("%d", n))
			}
			return client.get("/api/wiki/search", params)
		},
	})

	s.Register(Tool{
		Name:        "wiki_query",
		Description: "Synthesis query: asks an LLM to answer a question from wiki knowledge with citations.",
		InputSchema: obj(
			req("query", "string", "Natural language question to answer from the wiki"),
			opt("persist", "boolean", "Whether to persist the answer as a new wiki page"),
			opt("max_sources", "integer", "Maximum number of source pages to use (default: 10)"),
		),
		Handler: func(args map[string]any) (any, error) {
			body := map[string]any{}
			if q, ok := args["query"].(string); ok {
				body["query"] = q
			}
			if p, ok := args["persist"].(bool); ok {
				body["persist"] = p
			}
			if n := intArg(args, "max_sources", 0); n > 0 {
				body["max_sources"] = n
			}
			return client.post("/api/wiki/query", body)
		},
	})

	// --- Vault sync tool ---

	s.Register(Tool{
		Name:        "vault_sync",
		Description: "Trigger a full Obsidian vault sync: exports all published wiki pages to the configured vault directory.",
		InputSchema: obj(),
		Handler: func(args map[string]any) (any, error) {
			return client.post("/api/wiki/vault/sync", map[string]any{})
		},
	})
}

// apiClient is a minimal HTTP client for calling the Stratus API.
type apiClient struct {
	base string
	http *http.Client
}

func (c *apiClient) get(path string, params neturl.Values) (any, error) {
	u := c.base + path
	if len(params) > 0 {
		u += "?" + params.Encode()
	}
	req, err := http.NewRequest(http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("GET %s: %w", path, err)
	}
	defer resp.Body.Close()
	return c.decodeResponse(resp, "GET", path)
}

func (c *apiClient) post(path string, body any) (any, error) {
	return c.postContext(context.Background(), path, body)
}

// postContext is post that ctx can cancel; the server then sees the client disconnect.
func (c *apiClient) postContext(ctx context.Context, path string, body any) (any, error) {
	data, err := json.Marshal(body)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.base+path, bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("POST %s: %w", path, err)
	}
	defer resp.Body.Close()
	return c.decodeResponse(resp, "POST", path)
}

func (c *apiClient) put(path string, body any) (any, error) {
	data, err := json.Marshal(body)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequest(http.MethodPut, c.base+path, bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("PUT %s: %w", path, err)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("PUT %s: %w", path, err)
	}
	defer resp.Body.Close()
	return c.decodeResponse(resp, "PUT", path)
}

// decodeResponse checks the HTTP status code before decoding JSON.
func (c *apiClient) decodeResponse(resp *http.Response, method, path string) (any, error) {
	result, err := decodeJSON(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("%s %s: failed to decode response: %w", method, path, err)
	}
	if resp.StatusCode >= 400 {
		// Try to extract error message from response body
		if m, ok := result.(map[string]any); ok {
			if msg, ok := m["error"].(string); ok {
				return nil, fmt.Errorf("%s %s: %s (HTTP %d)", method, path, msg, resp.StatusCode)
			}
		}
		return nil, fmt.Errorf("%s %s: HTTP %d", method, path, resp.StatusCode)
	}
	return result, nil
}

func decodeJSON(r io.Reader) (any, error) {
	var result any
	if err := json.NewDecoder(r).Decode(&result); err != nil {
		return nil, err
	}
	return result, nil
}

// approvalText tells Vedenie who carries out the approved plan, from the "coordinator" outcome
// of the approve response: a Koordinátor that runs, Vedenie itself when none was asked for, or
// Vedenie because the one asked for did not start. A response without an outcome (an older
// server) is returned as it is; one without "requested" (also older) always asked for one.
func approvalText(res any) any {
	body, _ := res.(map[string]any)
	c, ok := body["coordinator"].(map[string]any)
	if !ok {
		return res
	}
	if started, _ := c["started"].(bool); started {
		label, _ := c["label"].(string)
		text := "Plán je schválený. Realizáciu robí Koordinátor v záložke „" + label + "“. Výsledok ti pošle správou; plán zatiaľ nerealizuj."
		if warning, _ := c["warning"].(string); warning != "" {
			text += " Upozornenie pre používateľa: " + warning + " Povedz mu to."
		}
		return text
	}
	if requested, has := c["requested"].(bool); has && !requested {
		return "Plán je schválený. Realizuj ho sám skillom superpowers:subagent-driven-development."
	}
	reason, _ := c["reason"].(string)
	return "Plán je schválený, ale Koordinátor sa nespustil: " + reason + ". Realizuj plán sám skillom superpowers:subagent-driven-development."
}

// agentsStatusText is one line per agent of GET /api/workflow-agents, worded like the
// dashboard's role line: role, plan tasks, difficulty, then how it stands.
func agentsStatusText(res any, now time.Time) string {
	body, _ := res.(map[string]any)
	agents, _ := body["agents"].([]any)
	if len(agents) == 0 {
		return "Žiadni agenti tejto relácie nebežia."
	}
	lines := make([]string, 0, len(agents))
	for _, raw := range agents {
		a, _ := raw.(map[string]any)
		lines = append(lines, agentStatusLine(a, now))
	}
	return strings.Join(lines, "\n")
}

var difficultyLabels = map[string]string{"simple": "jednoduchá", "normal": "bežná", "hard": "náročná"}

func agentStatusLine(a map[string]any, now time.Time) string {
	str := func(k string) string { v, _ := a[k].(string); return v }
	// An agent without a role has no Slovak name; its raw type would be read out in English.
	label := str("role_label")
	if label == "" {
		label = "Agent"
	}
	parts := []string{label}
	if final, _ := a["final"].(bool); final {
		parts = append(parts, "záverečná kontrola")
	} else if tasks, _ := a["tasks"].([]any); len(tasks) == 1 {
		parts = append(parts, fmt.Sprintf("úloha %v", tasks[0]))
	} else if len(tasks) > 1 {
		nums := make([]string, len(tasks))
		for i, t := range tasks {
			nums[i] = fmt.Sprint(t)
		}
		parts = append(parts, "úlohy "+strings.Join(nums, ", "))
	}
	if d := difficultyLabels[str("difficulty")]; d != "" {
		parts = append(parts, d)
	}
	switch str("status") {
	case "done":
		parts = append(parts, "hotovo")
		if v := str("verdict"); v != "" {
			parts = append(parts, v)
		}
	case "failed":
		parts = append(parts, "zlyhal")
	default:
		idle, _ := a["idle"].(bool)
		since, word := str("started_at"), "beží"
		if idle {
			since, word = str("last_activity"), "nečinný"
		}
		parts = append(parts, word+minutesSince(since, now))
		if tool := str("last_tool"); tool != "" {
			parts = append(parts, "posledný krok: "+tool)
		}
		if id := str("native_agent_id"); id != "" {
			parts = append(parts, "id: "+id)
		}
	}
	return strings.Join(parts, " · ")
}

// minutesSince is " 4 min" for a timestamp four minutes back, " menej ako minútu" under one
// minute, and empty when the timestamp does not parse.
func minutesSince(ts string, now time.Time) string {
	t, err := time.Parse(time.RFC3339, ts)
	if err != nil {
		return ""
	}
	if m := int(now.Sub(t) / time.Minute); m > 0 {
		return fmt.Sprintf(" %d min", m)
	}
	return " menej ako minútu"
}

// Schema helpers
// runningFlowOfSession returns the id of the running flow the session belongs to.
func runningFlowOfSession(client *apiClient, sessionID string) (string, error) {
	res, err := client.get("/api/flows", neturl.Values{"status": {"running"}, "limit": {"200"}})
	if err != nil {
		return "", fmt.Errorf("list running flows: %w", err)
	}
	body, _ := res.(map[string]any)
	flows, _ := body["flows"].([]any)
	for _, raw := range flows {
		f, _ := raw.(map[string]any)
		sessions, _ := f["sessions"].([]any)
		for _, sid := range sessions {
			if s, _ := sid.(string); s == sessionID {
				if id, _ := f["id"].(string); id != "" {
					return id, nil
				}
			}
		}
	}
	return "", fmt.Errorf("no running flow for this session")
}

func obj(fields ...map[string]any) map[string]any {
	properties := map[string]any{}
	required := []string{}
	for _, f := range fields {
		name := f["name"].(string)
		prop := map[string]any{"type": f["type"], "description": f["description"]}
		if f["type"] == "array" {
			if items, ok := f["items"].(map[string]any); ok {
				prop["items"] = items
			} else {
				prop["items"] = map[string]any{"type": "string"}
			}
		}
		properties[name] = prop
		if r, ok := f["required"].(bool); ok && r {
			required = append(required, name)
		}
	}
	schema := map[string]any{"type": "object", "properties": properties}
	if len(required) > 0 {
		schema["required"] = required
	}
	return schema
}

func req(name, typ, desc string) map[string]any {
	return map[string]any{"name": name, "type": typ, "description": desc, "required": true}
}

func opt(name, typ, desc string) map[string]any {
	return map[string]any{"name": name, "type": typ, "description": desc}
}

func intArg(args map[string]any, key string, def int) int {
	v, ok := args[key]
	if !ok {
		return def
	}
	switch n := v.(type) {
	case float64:
		return int(n)
	case int:
		return n
	}
	return def
}

func convertMemoryArgs(args map[string]any) map[string]any {
	result := make(map[string]any)
	for k, v := range args {
		switch k {
		case "importance":
			if s, ok := v.(string); ok {
				if f, err := strconv.ParseFloat(s, 64); err == nil {
					result[k] = f
					continue
				}
			}
		case "tags":
			if s, ok := v.(string); ok {
				var arr []string
				if json.Unmarshal([]byte(s), &arr) == nil {
					result[k] = arr
					continue
				}
			}
		}
		result[k] = v
	}
	return result
}
