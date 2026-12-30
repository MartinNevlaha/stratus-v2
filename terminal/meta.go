package terminal

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Terminal kinds.
const (
	KindLead  = "lead"  // a Claude Code session leading the project (Vedenie)
	KindShell = "shell" // the user's shell
	// KindCoordinator is the Claude Code session that runs an approved plan (Koordinátor).
	KindCoordinator = "coordinator"
	KindOpenCode    = "opencode" // an OpenCode session
)

// defaultLabel is the label of a terminal created without one, and of a
// holder that has no sidecar.
const defaultLabel = "Terminál"

// CreateOptions says what terminal CreateWith starts.
type CreateOptions struct {
	Kind           string   // KindLead, KindCoordinator, KindShell or KindOpenCode; "" is KindShell
	Label          string   // "" is "Terminál"
	PermissionMode string   // launch mode of a lead
	Command        []string // nil runs the user's shell
	Unset          []string // variables the holder and its child do not get
	Env            []string // extra NAME=value pairs the holder and its child get; they win over inherited ones
	FlowID         string   // the flow a coordinator runs, or the flow a resumed lead was opened for
	Model          string   // the model a lead or coordinator was launched with
	Effort         string   // the effort a lead or coordinator was launched with; "" when none was asked for
	SessionName    string   // the Remote Control and session name a lead was launched with; "" when it has none
	NoBypass       bool     // the session was launched without --allow-dangerously-skip-permissions
}

// Info describes a live terminal. NoBypass is true for a session launched without the bypass
// switch; a terminal of an older server has no such field and counts as launched with it.
type Info struct {
	ID             string    `json:"id"`
	Kind           string    `json:"kind"`
	Label          string    `json:"label"`
	PermissionMode string    `json:"permission_mode"`
	FlowID         string    `json:"flow_id,omitempty"`
	Model          string    `json:"model,omitempty"`
	Effort         string    `json:"effort,omitempty"`
	SessionName    string    `json:"session_name,omitempty"`
	NoBypass       bool      `json:"no_bypass,omitempty"`
	CreatedAt      time.Time `json:"created_at"`
}

// sidecar is the file next to a holder's socket with what its hello reply
// does not say, so that the next server lists the terminal the same way.
type sidecar struct {
	Kind           string    `json:"kind"`
	Label          string    `json:"label"`
	PermissionMode string    `json:"permission_mode"`
	FlowID         string    `json:"flow_id,omitempty"`
	Model          string    `json:"model,omitempty"`
	Effort         string    `json:"effort,omitempty"`
	SessionName    string    `json:"session_name,omitempty"`
	NoBypass       bool      `json:"no_bypass,omitempty"`
	CreatedAt      time.Time `json:"created_at"`
}

// writeSidecar saves info as the sidecar of the holder at sock, readable only
// by the user.
func writeSidecar(sock string, info Info) error {
	data, err := json.Marshal(sidecar{Kind: info.Kind, Label: info.Label, PermissionMode: info.PermissionMode, FlowID: info.FlowID,
		Model: info.Model, Effort: info.Effort, SessionName: info.SessionName, NoBypass: info.NoBypass, CreatedAt: info.CreatedAt})
	if err != nil {
		return fmt.Errorf("encode terminal sidecar: %w", err)
	}
	if err := os.WriteFile(holderFile(sock, ".json"), data, 0o600); err != nil {
		return fmt.Errorf("write terminal sidecar: %w", err)
	}
	return nil
}

// readInfo returns what the sidecar of the holder at sock says about terminal
// id. A holder without one, started by v0.26.0, is a shell labeled "Terminál",
// created when its socket was.
func readInfo(sock, id string) Info {
	data, err := os.ReadFile(holderFile(sock, ".json"))
	if err == nil {
		var sc sidecar
		if err = json.Unmarshal(data, &sc); err == nil {
			return Info{ID: id, Kind: sc.Kind, Label: sc.Label, PermissionMode: sc.PermissionMode, FlowID: sc.FlowID,
				Model: sc.Model, Effort: sc.Effort, SessionName: sc.SessionName, NoBypass: sc.NoBypass, CreatedAt: sc.CreatedAt}
		}
	}
	if !errors.Is(err, os.ErrNotExist) {
		log.Printf("terminal %s: read its sidecar: %v; listing it as a shell", id, err)
	}
	info := Info{ID: id, Kind: KindShell, Label: defaultLabel}
	if st, err := os.Stat(sock); err != nil {
		log.Printf("terminal %s: no creation time: %v", id, err)
	} else {
		info.CreatedAt = st.ModTime().UTC()
	}
	return info
}

// removeSidecar removes the sidecar of the holder at sock, if there is one.
func removeSidecar(sock string) {
	if err := os.Remove(holderFile(sock, ".json")); err != nil && !errors.Is(err, os.ErrNotExist) {
		log.Printf("terminal: remove sidecar: %v", err)
	}
}

// removeOrphanSidecars removes the sidecars among the entries of dir whose
// socket is gone: their holders have ended.
func removeOrphanSidecars(dir string, entries []os.DirEntry) {
	for _, e := range entries {
		name, ok := strings.CutSuffix(e.Name(), ".json")
		if !ok {
			continue
		}
		sock := filepath.Join(dir, name+".sock")
		if _, err := os.Stat(sock); errors.Is(err, os.ErrNotExist) {
			removeSidecar(sock)
		}
	}
}
