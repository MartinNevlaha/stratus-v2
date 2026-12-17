package api

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log"
	"mime/multipart"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode"
)

const (
	// maxTerminalUpload is the largest file content accepted, in bytes.
	maxTerminalUpload = 100 << 20
	// multipartEnvelope is headroom over maxTerminalUpload for the multipart framing and skipped parts.
	multipartEnvelope = 1 << 20
	// uploadRetention is how long an uploaded file is kept.
	uploadRetention = 7 * 24 * time.Hour
)

// terminalUploadHandler stores one uploaded file of any type under the user's
// cache directory and answers with its absolute path. field is the multipart
// form name the file arrives under.
func (s *Server) terminalUploadHandler(field string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		r.Body = http.MaxBytesReader(w, r.Body, maxTerminalUpload+multipartEnvelope)

		mr, err := r.MultipartReader()
		if err != nil {
			jsonErr(w, http.StatusBadRequest, "invalid multipart: "+err.Error())
			return
		}
		part, err := nextFormPart(mr, field)
		if err != nil {
			if isTooLarge(err) {
				jsonErr(w, http.StatusRequestEntityTooLarge, "file too large")
				return
			}
			jsonErr(w, http.StatusBadRequest, "missing file: "+err.Error())
			return
		}
		defer part.Close()

		cacheDir, err := os.UserCacheDir()
		if err != nil {
			jsonErr(w, http.StatusInternalServerError, "locate cache dir: "+err.Error())
			return
		}
		uploads := filepath.Join(cacheDir, "stratus", "uploads")
		if err := os.MkdirAll(uploads, 0o700); err != nil {
			jsonErr(w, http.StatusInternalServerError, "create uploads dir: "+err.Error())
			return
		}
		pruneUploads(uploads, time.Now().Add(-uploadRetention))

		dir := filepath.Join(uploads, randomID())
		if err := os.Mkdir(dir, 0o700); err != nil {
			jsonErr(w, http.StatusInternalServerError, "create upload dir: "+err.Error())
			return
		}
		name := uploadFileName(part.FileName())
		dest := filepath.Join(dir, name)

		if status, err := writeUpload(dest, part); err != nil {
			if err := os.RemoveAll(dir); err != nil {
				log.Printf("terminal upload: remove %s: %v", dir, err)
			}
			if status == http.StatusRequestEntityTooLarge {
				jsonErr(w, status, "file too large")
				return
			}
			jsonErr(w, status, err.Error())
			return
		}

		json200(w, map[string]string{
			"path":     dest,
			"filename": name,
		})
	}
}

// nextFormPart returns the first part whose form name is field.
func nextFormPart(mr *multipart.Reader, field string) (*multipart.Part, error) {
	for {
		part, err := mr.NextPart()
		if err != nil {
			if errors.Is(err, io.EOF) {
				return nil, fmt.Errorf("no %q part", field)
			}
			return nil, fmt.Errorf("read multipart: %w", err)
		}
		if part.FormName() == field {
			return part, nil
		}
		_ = part.Close()
	}
}

// writeUpload copies the part to a new 0600 file and reports the HTTP status
// to answer with when it fails.
func writeUpload(dest string, part io.Reader) (int, error) {
	dst, err := os.OpenFile(dest, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return http.StatusInternalServerError, fmt.Errorf("create file: %w", err)
	}
	n, err := io.Copy(dst, io.LimitReader(part, maxTerminalUpload+1))
	if cerr := dst.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		if isTooLarge(err) {
			return http.StatusRequestEntityTooLarge, err
		}
		return http.StatusInternalServerError, fmt.Errorf("write file: %w", err)
	}
	if n > maxTerminalUpload {
		return http.StatusRequestEntityTooLarge, errors.New("file too large")
	}
	return http.StatusOK, nil
}

func isTooLarge(err error) bool {
	var tooLarge *http.MaxBytesError
	return errors.As(err, &tooLarge)
}

// uploadFileName reduces a client-supplied filename to a safe base name.
func uploadFileName(raw string) string {
	name := strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, filepath.Base(raw))
	if name == "" || name == "." || name == ".." || name == "/" {
		return "file"
	}
	return name
}

// pruneUploads removes the direct children of dir last modified before cutoff.
// Failures are logged and never fail the upload.
func pruneUploads(dir string, cutoff time.Time) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		log.Printf("prune uploads: %v", err)
		return
	}
	for _, e := range entries {
		info, err := e.Info()
		if err != nil {
			log.Printf("prune uploads: %v", err)
			continue
		}
		if info.ModTime().Before(cutoff) {
			if err := os.RemoveAll(filepath.Join(dir, e.Name())); err != nil {
				log.Printf("prune uploads: %v", err)
			}
		}
	}
}

func randomID() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}
