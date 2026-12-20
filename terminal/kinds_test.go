package terminal

import (
	"encoding/json"
	"errors"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"
)

// watch attaches to s and returns a func that reports what the terminal has
// shown so far: its replay and the output after it.
func watch(t *testing.T, s *Session) func() string {
	t.Helper()
	var out recorder
	replay, _ := s.Attach(out.write)
	return func() string { return string(replay) + out.String() }
}

// waitShown waits until the terminal has shown want.
func waitShown(t *testing.T, shown func() string, want string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !strings.Contains(shown(), want) {
		if time.Now().After(deadline) {
			t.Fatalf("the terminal did not show %q; it showed %q", want, shown())
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// sidecarOf is the sidecar file of terminal id in m's folder.
func sidecarOf(m *Manager, id string) string {
	return holderFile(SocketPath(m.dir, id), ".json")
}

func TestCreateWith_RunsCommandInsteadOfShell(t *testing.T) {
	m := newTestManager(t)
	s, err := m.CreateWith("lead-1", CreateOptions{
		Kind:    KindLead,
		Command: []string{"/bin/sh", "-c", "echo lead-ok; sleep 30"},
	})
	if err != nil {
		t.Fatal(err)
	}
	waitShown(t, watch(t, s), "lead-ok")
}

func TestCreateWith_HolderEnvSetsTerminalIDAndDropsUnset(t *testing.T) {
	t.Setenv("ANTHROPIC_API_KEY", "x")
	m := newTestManager(t)
	s, err := m.CreateWith("lead-1", CreateOptions{
		Kind:    KindLead,
		Command: []string{"/bin/sh", "-c", `echo "id=$STRATUS_TERMINAL_ID key=${ANTHROPIC_API_KEY:-none}"; sleep 30`},
		Unset:   []string{"ANTHROPIC_API_KEY"},
	})
	if err != nil {
		t.Fatal(err)
	}
	waitShown(t, watch(t, s), "id=lead-1 key=none")
}

func TestList_ReportsKindLabelModeInCreationOrder(t *testing.T) {
	m := newTestManager(t)
	start := time.Now()
	// The ids sort the other way round: only the creation order puts the lead first.
	if _, err := m.CreateWith("t2", CreateOptions{Kind: KindLead, Label: "Vedenie", PermissionMode: "plan"}); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Create("t1"); err != nil {
		t.Fatal(err)
	}

	list := m.List()
	if len(list) != 2 {
		t.Fatalf("List() = %+v, want 2 terminals", list)
	}
	lead, shell := list[0], list[1]
	if lead.ID != "t2" || lead.Kind != KindLead || lead.Label != "Vedenie" || lead.PermissionMode != "plan" {
		t.Errorf("List()[0] = %+v, want the lead t2 labeled Vedenie in mode plan", lead)
	}
	if shell.ID != "t1" || shell.Kind != KindShell || shell.Label != "Terminál" || shell.PermissionMode != "" {
		t.Errorf("List()[1] = %+v, want the shell t1 labeled Terminál", shell)
	}
	if lead.CreatedAt.Before(start) || !lead.CreatedAt.Before(shell.CreatedAt) {
		t.Errorf("created at %v and %v, want both after %v and the lead first", lead.CreatedAt, shell.CreatedAt, start)
	}
}

func TestList_SameCreationTimeOrdersByID(t *testing.T) {
	dir := shortTempDir(t)
	for _, id := range []string{"d", "b", "c", "a"} {
		sock := SocketPath(dir, id)
		meta := `{"kind":"shell","label":"Terminál","permission_mode":"","created_at":"2026-12-17T10:00:00Z"}`
		if err := os.WriteFile(holderFile(sock, ".json"), []byte(meta), 0o600); err != nil {
			t.Fatal(err)
		}
		fakeHolder(t, sock, func(c net.Conn) {
			if typ, _, err := readFrame(c); err != nil || typ != frameHello {
				t.Errorf("fake holder %s: first frame 0x%02x (%v), want hello", id, typ, err)
			}
			reply := `{"version":1,"id":"` + id + `","pid":1,"started_at":"2026-12-17T10:00:00Z"}`
			if err := writeFrame(c, frameHelloReply, []byte(reply)); err != nil {
				t.Errorf("fake holder %s: %v", id, err)
			}
			_, _, _ = readFrame(c) // until the manager disconnects
		})
	}
	m, err := NewManager(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer m.Disconnect()

	var ids []string
	for _, info := range m.List() {
		ids = append(ids, info.ID)
	}
	if got := strings.Join(ids, ","); got != "a,b,c,d" {
		t.Fatalf("List() ids = %q, want a,b,c,d", got)
	}
}

func TestNewManager_ReadsMetaOfReattachedHolders(t *testing.T) {
	m1 := newTestManager(t)
	if _, err := m1.CreateWith("lead-1", CreateOptions{Kind: KindLead, Label: "Vedenie", PermissionMode: "plan"}); err != nil {
		t.Fatal(err)
	}
	before := m1.List()
	m1.Disconnect()

	m2, err := NewManager(m1.dir)
	if err != nil {
		t.Fatal(err)
	}
	defer m2.Disconnect()
	after := m2.List()
	if len(before) != 1 || len(after) != 1 {
		t.Fatalf("List() = %+v before the restart and %+v after, want one terminal", before, after)
	}
	if got, want := after[0], before[0]; got.ID != "lead-1" || got.Kind != KindLead || got.Label != "Vedenie" ||
		got.PermissionMode != "plan" || !got.CreatedAt.Equal(want.CreatedAt) {
		t.Fatalf("after the restart List()[0] = %+v, want %+v", got, want)
	}
	info, err := os.Stat(sidecarOf(m1, "lead-1"))
	if err != nil {
		t.Fatal(err)
	}
	if got := info.Mode().Perm(); got != 0o600 {
		t.Errorf("sidecar mode = %o, want 600", got)
	}
}

func TestNewManager_HolderWithoutMetaListsAsShell(t *testing.T) {
	m1 := newTestManager(t)
	if _, err := m1.CreateWith("lead-1", CreateOptions{Kind: KindLead, Label: "Vedenie", PermissionMode: "plan"}); err != nil {
		t.Fatal(err)
	}
	m1.Disconnect()
	// A holder started by v0.26.0 has no sidecar.
	if err := os.Remove(sidecarOf(m1, "lead-1")); err != nil {
		t.Fatal(err)
	}
	sock, err := os.Stat(SocketPath(m1.dir, "lead-1"))
	if err != nil {
		t.Fatal(err)
	}

	m2, err := NewManager(m1.dir)
	if err != nil {
		t.Fatal(err)
	}
	defer m2.Disconnect()
	list := m2.List()
	if len(list) != 1 {
		t.Fatalf("List() = %+v, want one terminal", list)
	}
	if got := list[0]; got.ID != "lead-1" || got.Kind != KindShell || got.Label != "Terminál" ||
		got.PermissionMode != "" || !got.CreatedAt.Equal(sock.ModTime()) {
		t.Fatalf("List()[0] = %+v, want a shell labeled Terminál created at %v", got, sock.ModTime())
	}
}

func TestNewManager_RemovesMetaOfGoneHolders(t *testing.T) {
	dir := shortTempDir(t)
	// The holder of t1 ended while no server ran: its socket is gone.
	exited := holderFile(SocketPath(dir, "t1"), ".json")
	// The holder of t2 was killed: its socket is left, and nobody listens on it.
	killed := SocketPath(dir, "t2")
	leaveDeadSocket(t, killed)
	for _, p := range []string{exited, holderFile(killed, ".json")} {
		if err := os.WriteFile(p, []byte(`{"kind":"lead","label":"Vedenie"}`), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	m, err := NewManager(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer m.Disconnect()
	assertGone(t, exited, killed, holderFile(killed, ".json"))
}

func TestNewManager_HostCmdPutsCommandAfterDoubleDash(t *testing.T) {
	scopeWas := scopeAvailable
	scopeAvailable = func() bool { return false }
	t.Cleanup(func() { scopeAvailable = scopeWas })
	m, err := NewManager(filepath.Join(shortTempDir(t), "pty"))
	if err != nil {
		t.Fatal(err)
	}
	defer m.Disconnect()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ command, want []string }{
		{nil, []string{exe, "pty-host", "--socket", "/s", "--id", "x"}},
		{[]string{"claude", "--model", "fable"}, []string{exe, "pty-host", "--socket", "/s", "--id", "x", "--", "claude", "--model", "fable"}},
	} {
		if got := m.hostCmd("/s", "x", tc.command).Args; !slices.Equal(got, tc.want) {
			t.Errorf("hostCmd(/s, x, %q) runs %q, want %q", tc.command, got, tc.want)
		}
	}
}

func TestClose_EndsHolderRemovesMetaAndCallsOnExit(t *testing.T) {
	m := newTestManager(t)
	exits := make(chan string, 4)
	m.OnExit(func(id string) { exits <- id })
	s, err := m.CreateWith("lead-1", CreateOptions{Kind: KindLead, Label: "Vedenie"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(sidecarOf(m, "lead-1")); err != nil {
		t.Fatalf("sidecar of a running terminal: %v", err)
	}

	if err := m.Close("lead-1"); err != nil {
		t.Fatalf("Close: %v", err)
	}
	select {
	case id := <-exits:
		if id != "lead-1" {
			t.Fatalf("OnExit(%q), want lead-1", id)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("OnExit was not called within 5 s")
	}
	waitDone(t, s)
	if err := syscall.Kill(s.PID(), 0); !errors.Is(err, syscall.ESRCH) {
		t.Fatalf("shell %d: kill(pid, 0) = %v, want ESRCH", s.PID(), err)
	}
	assertGone(t, sidecarOf(m, "lead-1"))
	if list := m.List(); len(list) != 0 {
		t.Fatalf("List() = %+v after Close, want none", list)
	}
	select {
	case id := <-exits:
		t.Fatalf("OnExit(%q) called a second time", id)
	case <-time.After(300 * time.Millisecond):
	}

	if err := m.Close("nope"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Close(nope) = %v, want ErrNotFound", err)
	}
}

func TestOnExit_NotCalledOnDisconnect(t *testing.T) {
	m1 := newTestManager(t)
	exits1 := make(chan string, 4)
	m1.OnExit(func(id string) { exits1 <- id })
	if _, err := m1.Create("t1"); err != nil {
		t.Fatal(err)
	}
	m1.Disconnect()

	// The terminal lives on for the next manager, which reports its end.
	m2, err := NewManager(m1.dir)
	if err != nil {
		t.Fatal(err)
	}
	defer m2.Disconnect()
	exits2 := make(chan string, 4)
	m2.OnExit(func(id string) { exits2 <- id })
	if err := m2.Close("t1"); err != nil {
		t.Fatalf("Close after the restart: %v", err)
	}
	select {
	case <-exits2:
	case <-time.After(5 * time.Second):
		t.Fatal("the next manager did not report the exit")
	}
	select {
	case id := <-exits1:
		t.Fatalf("the disconnected manager called OnExit(%q)", id)
	case <-time.After(200 * time.Millisecond):
	}
}

func TestAttachNotify_TellsReplacedSubscriber(t *testing.T) {
	m := newTestManager(t)
	s, err := m.Create("t1")
	if err != nil {
		t.Fatal(err)
	}
	var first, second, third recorder
	release := make(chan struct{}, 1)
	replaced := make(chan struct{}, 4)
	s.AttachNotify(first.write, func() {
		<-release // a slow callback must not hold up the attach that replaced it
		replaced <- struct{}{}
	})
	attached := make(chan struct{})
	go func() {
		s.AttachNotify(second.write, nil)
		close(attached)
	}()
	select {
	case <-attached:
	case <-time.After(5 * time.Second):
		t.Fatal("AttachNotify waited for the replaced subscriber's callback")
	}
	release <- struct{}{}
	select {
	case <-replaced:
	case <-time.After(3 * time.Second):
		t.Fatal("the replaced subscriber was not told")
	}

	before := first.String()
	if err := s.Write([]byte("echo after-takeover\n")); err != nil {
		t.Fatal(err)
	}
	waitFor(t, func() bool { return printed("after-takeover")(second.String()) })
	if got := first.String(); got != before {
		t.Fatalf("the replaced subscriber got output %q", strings.TrimPrefix(got, before))
	}

	// The callback belongs to the first subscriber only: later attaches do not run it.
	s.AttachNotify(third.write, nil)
	release <- struct{}{}
	select {
	case <-replaced:
		t.Fatal("the replaced subscriber was told a second time")
	case <-time.After(200 * time.Millisecond):
	}
}

func TestHolderEnv_ReplacesTerminalID(t *testing.T) {
	for _, tc := range []struct {
		base, unset, want []string
	}{
		{[]string{"A=1", "STRATUS_TERMINAL_ID=old", "K=2"}, []string{"K"}, []string{"A=1", "STRATUS_TERMINAL_ID=new"}},
		// Only whole names match.
		{[]string{"KEY=1", "K_2=2", "STRATUS_TERMINAL_IDS=3"}, []string{"K"}, []string{"KEY=1", "K_2=2", "STRATUS_TERMINAL_IDS=3", "STRATUS_TERMINAL_ID=new"}},
	} {
		if got := holderEnv(tc.base, "new", tc.unset); !slices.Equal(got, tc.want) {
			t.Errorf("holderEnv(%q, new, %q) = %q, want %q", tc.base, tc.unset, got, tc.want)
		}
	}
}

func TestCreate_CoordinatorEnvAndFlow(t *testing.T) {
	// An inherited STRATUS_ROLE must lose to the one in Env.
	t.Setenv("STRATUS_ROLE", "lead")
	m := newTestManager(t)
	s, err := m.CreateWith("coordinator-1", CreateOptions{
		Kind:    KindCoordinator,
		Label:   "Koordinátor",
		FlowID:  "flow-7",
		Env:     []string{"STRATUS_ROLE=coordinator", "STRATUS_FLOW_ID=flow-7"},
		Command: []string{"/bin/sh", "-c", `echo "role=$STRATUS_ROLE flow=$STRATUS_FLOW_ID id=$STRATUS_TERMINAL_ID"; sleep 30`},
	})
	if err != nil {
		t.Fatal(err)
	}
	waitShown(t, watch(t, s), "role=coordinator flow=flow-7 id=coordinator-1")

	list := m.List()
	if len(list) != 1 || list[0].Kind != KindCoordinator || list[0].FlowID != "flow-7" || list[0].Label != "Koordinátor" {
		t.Fatalf("List() = %+v, want one coordinator terminal of flow-7 labeled Koordinátor", list)
	}
}

func TestSidecar_KeepsFlowID(t *testing.T) {
	m1 := newTestManager(t)
	if _, err := m1.CreateWith("coordinator-1", CreateOptions{Kind: KindCoordinator, Label: "Koordinátor", FlowID: "flow-7"}); err != nil {
		t.Fatal(err)
	}
	m1.Disconnect()

	m2, err := NewManager(m1.dir)
	if err != nil {
		t.Fatal(err)
	}
	defer m2.Disconnect()
	list := m2.List()
	if len(list) != 1 || list[0].Kind != KindCoordinator || list[0].FlowID != "flow-7" {
		t.Fatalf("after the restart List() = %+v, want the coordinator of flow-7", list)
	}
}

func TestSidecar_KeepsSessionName(t *testing.T) {
	m1 := newTestManager(t)
	const name = "Vedenie · shop · 20.12. 14:05"
	// CreateWith builds the Info from the options and writes the sidecar.
	if _, err := m1.CreateWith("lead-1", CreateOptions{Kind: KindLead, Label: "Vedenie", SessionName: name}); err != nil {
		t.Fatal(err)
	}
	if list := m1.List(); len(list) != 1 || list[0].SessionName != name {
		t.Fatalf("List() = %+v, want SessionName %q", list, name)
	}
	m1.Disconnect()

	m2, err := NewManager(m1.dir)
	if err != nil {
		t.Fatal(err)
	}
	defer m2.Disconnect()
	if list := m2.List(); len(list) != 1 || list[0].SessionName != name {
		t.Fatalf("after the restart List() = %+v, want SessionName %q", list, name)
	}
}

func TestLiveForFlow(t *testing.T) {
	m := newTestManager(t)
	if _, ok := m.LiveForFlow("flow-7"); ok {
		t.Fatal("LiveForFlow found a coordinator in an empty manager")
	}
	// A lead or shell that happens to carry the flow id is not its coordinator.
	if _, err := m.CreateWith("lead-1", CreateOptions{Kind: KindLead, FlowID: "flow-7"}); err != nil {
		t.Fatal(err)
	}
	if _, err := m.CreateWith("coordinator-2", CreateOptions{Kind: KindCoordinator, FlowID: "flow-8"}); err != nil {
		t.Fatal(err)
	}
	if _, ok := m.LiveForFlow("flow-7"); ok {
		t.Fatal("LiveForFlow(flow-7) found a terminal, want none: no coordinator runs it")
	}
	if _, err := m.CreateWith("coordinator-1", CreateOptions{Kind: KindCoordinator, FlowID: "flow-7"}); err != nil {
		t.Fatal(err)
	}
	got, ok := m.LiveForFlow("flow-7")
	if !ok || got.ID != "coordinator-1" {
		t.Fatalf("LiveForFlow(flow-7) = %+v, %v, want coordinator-1", got, ok)
	}

	// Once the coordinator has exited, the flow has none.
	if err := m.Close("coordinator-1"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, func() bool { _, ok := m.LiveForFlow("flow-7"); return !ok })
	if got, ok := m.LiveForFlow("flow-8"); !ok || got.ID != "coordinator-2" {
		t.Errorf("LiveForFlow(flow-8) = %+v, %v, want coordinator-2", got, ok)
	}
}

func TestSidecar_KeepsModelAndEffort(t *testing.T) {
	m1 := newTestManager(t)
	if _, err := m1.CreateWith("lead-1", CreateOptions{Kind: KindLead, Label: "Vedenie", Model: "opus", Effort: "high"}); err != nil {
		t.Fatal(err)
	}
	if list := m1.List(); len(list) != 1 || list[0].Model != "opus" || list[0].Effort != "high" {
		t.Fatalf("List() = %+v, want the lead with opus at high effort", list)
	}
	m1.Disconnect()

	m2, err := NewManager(m1.dir)
	if err != nil {
		t.Fatal(err)
	}
	defer m2.Disconnect()
	list := m2.List()
	if len(list) != 1 || list[0].Model != "opus" || list[0].Effort != "high" {
		t.Fatalf("after the restart List() = %+v, want the lead with opus at high effort", list)
	}
}

func TestSidecar_KeepsNoBypass(t *testing.T) {
	m1 := newTestManager(t)
	// CreateWith builds the Info from the options and writes the sidecar.
	if _, err := m1.CreateWith("lead-1", CreateOptions{Kind: KindLead, Label: "Vedenie", NoBypass: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := m1.CreateWith("lead-2", CreateOptions{Kind: KindLead, Label: "Vedenie 2"}); err != nil {
		t.Fatal(err)
	}
	check := func(when string, list []Info) {
		t.Helper()
		byID := map[string]Info{}
		for _, in := range list {
			byID[in.ID] = in
		}
		if !byID["lead-1"].NoBypass || byID["lead-2"].NoBypass {
			t.Fatalf("%s List() = %+v, want NoBypass on lead-1 only", when, list)
		}
	}
	check("before the restart", m1.List())
	m1.Disconnect()

	m2, err := NewManager(m1.dir)
	if err != nil {
		t.Fatal(err)
	}
	defer m2.Disconnect()
	check("after the restart", m2.List())
}

func TestInfo_NoBypassIsOmittedWhenFalse(t *testing.T) {
	off, err := json.Marshal(Info{ID: "lead-1"})
	if err != nil {
		t.Fatal(err)
	}
	on, err := json.Marshal(Info{ID: "lead-1", NoBypass: true})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(off), "no_bypass") || !strings.Contains(string(on), `"no_bypass":true`) {
		t.Errorf("off = %s, on = %s", off, on)
	}
}
