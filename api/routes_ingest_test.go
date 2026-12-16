package api

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

const wikiOffBody = `{"error":"wiki runtime is off (set wiki.enabled in .stratus.json)"}`

func TestHandleIngest_WikiOff_Returns503(t *testing.T) {
	database := setupTestDB(t)
	defer database.Close()
	server := &Server{db: database, wiki: nil}

	req := httptest.NewRequest(http.MethodPost, "/api/ingest", bytes.NewBufferString(`{"source":"notes.md"}`))
	w := httptest.NewRecorder()

	server.handleIngest(w, req)

	if w.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected 503, got %d: %s", w.Code, w.Body.String())
	}
	if got := strings.TrimSpace(w.Body.String()); got != wikiOffBody {
		t.Errorf("body = %s, want %s", got, wikiOffBody)
	}
}

func TestHandleClusterRun_WikiOff_Returns503(t *testing.T) {
	database := setupTestDB(t)
	defer database.Close()
	server := &Server{db: database, wiki: nil}

	req := httptest.NewRequest(http.MethodPost, "/api/wiki/cluster/run", nil)
	w := httptest.NewRecorder()

	server.handleClusterRun(w, req)

	if w.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected 503, got %d: %s", w.Code, w.Body.String())
	}
	if got := strings.TrimSpace(w.Body.String()); got != wikiOffBody {
		t.Errorf("body = %s, want %s", got, wikiOffBody)
	}
}
