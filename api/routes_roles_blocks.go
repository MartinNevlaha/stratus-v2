package api

import (
	"bufio"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/MartinNevlaha/stratus-v2/hooks"
)

// roleBlocksDays is how far back GET /api/roles/blocks counts.
const roleBlocksDays = 30

// maxDenialLine is the longest denial record read; a longer line is skipped.
const maxDenialLine = 1 << 20

func (s *Server) registerRoleBlocksRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/roles/blocks", s.handleGetRoleBlocks)
}

// handleGetRoleBlocks counts, per hook, the denials of the last 30 days in the file the
// hooks append to. A record that carries a cwd counts only when that directory is inside
// this project; a line that is not JSON or has no readable time is skipped.
func (s *Server) handleGetRoleBlocks(w http.ResponseWriter, r *http.Request) {
	counts := map[string]int{}
	if s.cfg == nil || s.cfg.DataDir == "" {
		json200(w, map[string]any{"days": roleBlocksDays, "counts": counts})
		return
	}
	f, err := os.Open(filepath.Join(s.cfg.DataDir, hooks.DenialLogName))
	if errors.Is(err, os.ErrNotExist) {
		json200(w, map[string]any{"days": roleBlocksDays, "counts": counts})
		return
	}
	if err != nil {
		log.Printf("roles: open denial log: %v", err)
		jsonErr(w, http.StatusInternalServerError, "read blocks failed")
		return
	}
	defer f.Close()

	since := time.Now().AddDate(0, 0, -roleBlocksDays)
	reader := bufio.NewReaderSize(f, maxDenialLine)
	for {
		line, err := reader.ReadSlice('\n')
		if errors.Is(err, bufio.ErrBufferFull) {
			// A line over the cap is corrupt: drop the rest of it and go on.
			for errors.Is(err, bufio.ErrBufferFull) {
				_, err = reader.ReadSlice('\n')
			}
		} else if len(line) > 0 {
			s.countDenial(counts, line, since)
		}
		if err == io.EOF {
			break
		}
		if err != nil {
			log.Printf("roles: read denial log: %v", err)
			jsonErr(w, http.StatusInternalServerError, "read blocks failed")
			return
		}
	}
	json200(w, map[string]any{"days": roleBlocksDays, "counts": counts})
}

// countDenial adds one log line to counts when it is recent and belongs to this project.
func (s *Server) countDenial(counts map[string]int, line []byte, since time.Time) {
	var rec struct {
		TS   string `json:"ts"`
		Hook string `json:"hook"`
		Cwd  string `json:"cwd"`
	}
	if json.Unmarshal(line, &rec) != nil || rec.Hook == "" {
		return
	}
	ts, err := time.Parse(time.RFC3339, rec.TS)
	if err != nil || ts.Before(since) {
		return
	}
	if rec.Cwd != "" && !s.insideProject(rec.Cwd) {
		return
	}
	counts[rec.Hook]++
}

// insideProject reports whether dir is the project root or below it.
func (s *Server) insideProject(dir string) bool {
	rel, err := filepath.Rel(s.projectRoot, dir)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}
