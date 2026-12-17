package api

import (
	"bytes"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"testing"
	"time"
)

// uploadViaRoute posts a multipart body with one part to the given route.
func uploadViaRoute(t *testing.T, route, field, filename string, body io.Reader) *httptest.ResponseRecorder {
	t.Helper()
	pr, pw := io.Pipe()
	mw := multipart.NewWriter(pw)
	go func() {
		part, err := mw.CreateFormFile(field, filename)
		if err == nil {
			_, err = io.Copy(part, body)
		}
		if err == nil {
			err = mw.Close()
		}
		pw.CloseWithError(err)
	}()
	req := httptest.NewRequest(http.MethodPost, route, pr)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	rec := httptest.NewRecorder()
	mux := http.NewServeMux()
	s := &Server{}
	mux.HandleFunc("POST /api/terminal/upload", s.terminalUploadHandler("file"))
	mux.HandleFunc("POST /api/terminal/upload-image", s.terminalUploadHandler("image"))
	mux.ServeHTTP(rec, req)
	io.Copy(io.Discard, pr) // let the writer goroutine finish when the handler stopped early
	return rec
}

type uploadAnswer struct {
	Path     string `json:"path"`
	Filename string `json:"filename"`
}

func decodeUploadAnswer(t *testing.T, rec *httptest.ResponseRecorder) uploadAnswer {
	t.Helper()
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body %s", rec.Code, rec.Body.String())
	}
	var a uploadAnswer
	if err := json.Unmarshal(rec.Body.Bytes(), &a); err != nil {
		t.Fatalf("decode answer: %v", err)
	}
	return a
}

func TestTerminalUpload_StoresAnyFilePrivately(t *testing.T) {
	cache := t.TempDir()
	t.Setenv("XDG_CACHE_HOME", cache)
	content := []byte("%PDF-1.4 fake pdf content")

	rec := uploadViaRoute(t, "/api/terminal/upload", "file", "spec.pdf", bytes.NewReader(content))
	a := decodeUploadAnswer(t, rec)

	re := regexp.MustCompile("^" + regexp.QuoteMeta(filepath.Join(cache, "stratus", "uploads")) + "/[0-9a-f]{32}/spec\\.pdf$")
	if !re.MatchString(a.Path) {
		t.Fatalf("path = %q", a.Path)
	}
	if a.Filename != "spec.pdf" {
		t.Errorf("filename = %q", a.Filename)
	}
	got, err := os.ReadFile(a.Path)
	if err != nil || !bytes.Equal(got, content) {
		t.Fatalf("content mismatch: %v", err)
	}
	for path, want := range map[string]os.FileMode{
		a.Path:                             0o600,
		filepath.Dir(a.Path):               0o700,
		filepath.Dir(filepath.Dir(a.Path)): 0o700,
	} {
		fi, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if fi.Mode().Perm() != want {
			t.Errorf("%s mode = %o, want %o", path, fi.Mode().Perm(), want)
		}
	}
}

func TestTerminalUpload_StripsPathFromName(t *testing.T) {
	cache := t.TempDir()
	t.Setenv("XDG_CACHE_HOME", cache)
	re := regexp.MustCompile("/[0-9a-f]{32}/(.+)$")

	for name, want := range map[string]string{"../../etc/passwd": "passwd", "..": "file", "/": "file", `a\b.txt`: `a\b.txt`} {
		a := decodeUploadAnswer(t, uploadViaRoute(t, "/api/terminal/upload", "file", name, bytes.NewReader([]byte("x"))))
		m := re.FindStringSubmatch(a.Path)
		if m == nil || m[1] != want || a.Filename != want {
			t.Errorf("name %q: path %q filename %q, want %q", name, a.Path, a.Filename, want)
		}
		if _, err := os.Stat(a.Path); err != nil {
			t.Errorf("name %q: %v", name, err)
		}
	}
}

func TestTerminalUpload_TooLarge413(t *testing.T) {
	cache := t.TempDir()
	t.Setenv("XDG_CACHE_HOME", cache)
	const max = 100 << 20

	// Exactly the limit is accepted, one byte more is refused.
	ok := uploadViaRoute(t, "/api/terminal/upload", "file", "big.bin", io.LimitReader(zeroReader{}, max))
	decodeUploadAnswer(t, ok)

	rec := uploadViaRoute(t, "/api/terminal/upload", "file", "big.bin", io.LimitReader(zeroReader{}, max+1))
	if rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("status = %d, want 413", rec.Code)
	}
	entries, err := os.ReadDir(filepath.Join(cache, "stratus", "uploads"))
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 {
		t.Errorf("uploads has %d entries, want only the accepted one", len(entries))
	}
}

type zeroReader struct{}

func (zeroReader) Read(p []byte) (int, error) {
	clear(p)
	return len(p), nil
}

func TestTerminalUpload_ImageAliasStillWorks(t *testing.T) {
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	rec := uploadViaRoute(t, "/api/terminal/upload-image", "image", "shot.png", bytes.NewReader([]byte("png")))
	a := decodeUploadAnswer(t, rec)
	if a.Filename != "shot.png" {
		t.Errorf("filename = %q", a.Filename)
	}
}

func TestTerminalUpload_PrunesOldUploads(t *testing.T) {
	cache := t.TempDir()
	t.Setenv("XDG_CACHE_HOME", cache)
	uploads := filepath.Join(cache, "stratus", "uploads")
	old, recent := filepath.Join(uploads, "old"), filepath.Join(uploads, "recent")
	for _, d := range []string{old, recent} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	now := time.Now()
	if err := os.Chtimes(old, now, now.Add(-8*24*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(recent, now, now.Add(-6*24*time.Hour)); err != nil {
		t.Fatal(err)
	}

	decodeUploadAnswer(t, uploadViaRoute(t, "/api/terminal/upload", "file", "a.txt", bytes.NewReader([]byte("a"))))

	if _, err := os.Stat(old); !os.IsNotExist(err) {
		t.Errorf("8-day-old dir still there: %v", err)
	}
	if _, err := os.Stat(recent); err != nil {
		t.Errorf("6-day-old dir removed: %v", err)
	}
}

func TestTerminalUpload_MissingFieldReturns400(t *testing.T) {
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	rec := uploadViaRoute(t, "/api/terminal/upload", "other", "a.txt", bytes.NewReader([]byte("a")))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", rec.Code)
	}
}

func TestUploadFileName_DropsControlCharacters(t *testing.T) {
	cases := []struct{ name, raw, want string }{
		{"newline and escape", "a\nb\x1b[31m.txt", "ab[31m.txt"},
		{"carriage return", "a\rb.txt", "ab.txt"},
		{"delete", "a\x7fb.txt", "ab.txt"},
		{"C1 control", "a\u009bb.txt", "ab.txt"},
		{"empty", "", "file"},
		{"dot", ".", "file"},
		{"dot dot", "..", "file"},
		{"only a control character", "\x1b", "file"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := uploadFileName(c.raw); got != c.want {
				t.Errorf("uploadFileName(%q) = %q, want %q", c.raw, got, c.want)
			}
		})
	}
}

func TestTerminalUpload_DropsControlCharactersFromEncodedName(t *testing.T) {
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	// The RFC 2231 form carries control characters a plain filename could not.
	body := "--b\r\n" +
		"Content-Disposition: form-data; name=\"file\"; filename*=UTF-8''a%0Ab%1B%5B31m.txt\r\n" +
		"Content-Type: text/plain\r\n\r\n" +
		"x\r\n--b--\r\n"
	req := httptest.NewRequest(http.MethodPost, "/api/terminal/upload", bytes.NewReader([]byte(body)))
	req.Header.Set("Content-Type", "multipart/form-data; boundary=b")
	rec := httptest.NewRecorder()
	(&Server{}).terminalUploadHandler("file")(rec, req)

	a := decodeUploadAnswer(t, rec)
	if a.Filename != "ab[31m.txt" || filepath.Base(a.Path) != "ab[31m.txt" {
		t.Errorf("filename %q, path %q, want the name ab[31m.txt", a.Filename, a.Path)
	}
}
