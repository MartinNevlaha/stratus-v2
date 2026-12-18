package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/MartinNevlaha/stratus-v2/flow"
	"github.com/MartinNevlaha/stratus-v2/roles"
)

// rolesCheckServer is a flow server, with the approved two-task plan of session s1
// (both tasks normal), whose roles layers live in temp directories.
func rolesCheckServer(t *testing.T) (*Server, http.Handler, flow.Flow) {
	t.Helper()
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	s, h := flowTestServer(t)
	s.projectRoot = t.TempDir()
	f := startFlowWithPlan(t, h)
	if w := doFlow(h, "POST", "/api/flows/"+f.ID+"/approve", `{"summary":"ok"}`); w.Code != http.StatusOK {
		t.Fatalf("approve = %d %s", w.Code, w.Body.String())
	}
	mux := http.NewServeMux()
	s.registerFlowRoutes(mux)
	s.registerRolesCheckRoutes(mux)
	return s, mux, f
}

func checkBody(agent, model, effort, prompt string) string {
	b, _ := json.Marshal(map[string]string{"session_id": "s1", "tool_use_id": "tu1", "subagent_type": agent,
		"model": model, "effort": effort, "prompt": prompt})
	return string(b)
}

type checkAnswer struct {
	Allow  bool   `json:"allow"`
	Reason string `json:"reason"`
}

func doCheck(t *testing.T, h http.Handler, body string) checkAnswer {
	t.Helper()
	w := doFlow(h, "POST", "/api/roles/check", body)
	if w.Code != http.StatusOK {
		t.Fatalf("check = %d %s", w.Code, w.Body.String())
	}
	var a checkAnswer
	if err := json.Unmarshal(w.Body.Bytes(), &a); err != nil {
		t.Fatalf("decode %s: %v", w.Body.String(), err)
	}
	return a
}

func TestRolesCheck_RecordsLaunch(t *testing.T) {
	s, h, _ := rolesCheckServer(t)
	a := doCheck(t, h, checkBody("implementacia", "sonnet", "medium", "Do it.\nStratus: task 1"))
	if !a.Allow || a.Reason != "" {
		t.Fatalf("answer = %+v", a)
	}
	if len(s.roleLaunches) != 1 {
		t.Fatalf("launches = %+v", s.roleLaunches)
	}
	l := s.roleLaunches[0]
	if l.SessionID != "s1" || l.ToolUseID != "tu1" || l.Role != roles.Implement || l.Difficulty != flow.Normal ||
		l.Model != "sonnet" || l.Effort != "medium" || l.Raised != "" || len(l.Tasks) != 1 || l.Tasks[0] != 1 || l.At.IsZero() {
		t.Errorf("launch = %+v", l)
	}
}

func TestRolesCheck_DenyIsNotRecorded(t *testing.T) {
	s, h, _ := rolesCheckServer(t)
	a := doCheck(t, h, checkBody("implementacia", "haiku", "low", "Stratus: task 1"))
	want := `Implementácia, úloha 1 je bežná: model sonnet, úroveň medium. Zavolaj agenta s model: "sonnet" a effort: "medium".`
	if a.Allow || a.Reason != want {
		t.Fatalf("answer = %+v", a)
	}
	if len(s.roleLaunches) != 0 {
		t.Errorf("launches = %+v", s.roleLaunches)
	}
}

func TestRolesCheck_RaiseWritesFlowHistory(t *testing.T) {
	s, h, f := rolesCheckServer(t)
	a := doCheck(t, h, checkBody("implementacia", "sonnet", "high", "Stratus: task 1; raise: BLOCKED twice"))
	if !a.Allow {
		t.Fatalf("answer = %+v", a)
	}
	got := decodeFlow(t, doFlow(h, "GET", "/api/flows/"+f.ID, ""))
	last := got.History[len(got.History)-1]
	if last.By != "vedenie" || last.Change != "Zvýšený stupeň pre Implementácia: bežná → náročná" || last.Reason != "BLOCKED twice" {
		t.Errorf("history = %+v", last)
	}
	if l := s.roleLaunches[0]; l.Raised != "BLOCKED twice" || l.Difficulty != flow.Hard {
		t.Errorf("launch = %+v", l)
	}
}

func TestRolesCheck_NoFlowSessionStillChecked(t *testing.T) {
	s, h, _ := rolesCheckServer(t)
	body := strings.Replace(checkBody("kontrola", "opus", "high", "Stratus: difficulty hard"), `"s1"`, `"other"`, 1)
	if a := doCheck(t, h, body); !a.Allow {
		t.Fatalf("answer = %+v", a)
	}
	if len(s.roleLaunches) != 1 || s.roleLaunches[0].Role != roles.Review {
		t.Errorf("launches = %+v", s.roleLaunches)
	}
}

func TestRolesCheck_NonRoleAgent400(t *testing.T) {
	_, h, _ := rolesCheckServer(t)
	for _, agent := range []string{"general-purpose", "", "delivery-debugger"} {
		w := doFlow(h, "POST", "/api/roles/check", checkBody(agent, "opus", "high", "Stratus: final"))
		if w.Code != http.StatusBadRequest {
			t.Errorf("agent %q = %d %s, want 400", agent, w.Code, w.Body.String())
		}
	}
	if w := doFlow(h, "POST", "/api/roles/check", "not json"); w.Code != http.StatusBadRequest {
		t.Errorf("bad body = %d, want 400", w.Code)
	}
}

func TestRolesCheck_KeepsLastFiveHundredLaunches(t *testing.T) {
	s, h, _ := rolesCheckServer(t)
	for i := 0; i < maxRoleLaunches+5; i++ {
		body := strings.Replace(checkBody("kontrola", "opus", "high", "Stratus: final"), "tu1", fmt.Sprintf("tu%d", i), 1)
		if a := doCheck(t, h, body); !a.Allow {
			t.Fatalf("answer = %+v", a)
		}
	}
	if len(s.roleLaunches) != maxRoleLaunches {
		t.Fatalf("kept %d launches, want %d", len(s.roleLaunches), maxRoleLaunches)
	}
	if first := s.roleLaunches[0].ToolUseID; first != "tu5" {
		t.Errorf("oldest kept = %s, want tu5", first)
	}
}

func TestRolesCheck_BrokenRolesFileIsNamed(t *testing.T) {
	_, h, _ := rolesCheckServer(t)
	global := roles.GlobalPath()
	if err := os.MkdirAll(filepath.Dir(global), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(global, []byte(`{"agents": SECRET-TOKEN}`), 0o644); err != nil {
		t.Fatal(err)
	}

	w := doFlow(h, "POST", "/api/roles/check", checkBody("implementacia", "sonnet", "medium", "Stratus: task 1"))

	var out struct {
		Error string `json:"error"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil || w.Code != http.StatusInternalServerError {
		t.Fatalf("check = %d %s, want 500 with an error", w.Code, w.Body.String())
	}
	want := "roles file " + global + ": invalid character 'S' looking for beginning of value"
	if out.Error != want {
		t.Errorf("error = %q, want %q", out.Error, want)
	}
	if strings.Contains(out.Error, "SECRET-TOKEN") {
		t.Errorf("error %q shows the file's content", out.Error)
	}
}

func TestRolesCheck_UnreadableProjectFileIsNamed(t *testing.T) {
	s, h, _ := rolesCheckServer(t)
	project := filepath.Join(s.projectRoot, ".stratus.json")
	if err := os.Mkdir(project, 0o755); err != nil { // a directory cannot be read as a file
		t.Fatal(err)
	}

	w := doFlow(h, "POST", "/api/roles/check", checkBody("implementacia", "sonnet", "medium", "Stratus: task 1"))

	if want := `{"error":"roles file ` + project + `: is a directory"}`; w.Code != http.StatusInternalServerError || strings.TrimSpace(w.Body.String()) != want {
		t.Errorf("check = %d %s, want 500 %s", w.Code, w.Body.String(), want)
	}
}
