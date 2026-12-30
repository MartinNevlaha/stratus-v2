package hooks

import (
	"os"
	"testing"
)

// Denials are appended to <data dir>/hook_denials.jsonl; without this the tests would write
// into the developer's real Stratus data directory.
func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "stratus-hooks-test-")
	if err != nil {
		panic(err)
	}
	os.Setenv("STRATUS_DATA_DIR", dir)
	// A Koordinátor or lead session runs `go test` with its own role variables set; the tests that
	// need them set them themselves.
	for _, name := range []string{"STRATUS_ROLE", "STRATUS_FLOW_ID", "STRATUS_PROJECT_ROOT", "CLAUDE_CODE_ENTRYPOINT"} {
		os.Unsetenv(name)
	}
	code := m.Run()
	os.RemoveAll(dir)
	os.Exit(code)
}
