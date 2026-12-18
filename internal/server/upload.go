package server

import (
	"errors"
	"io"
	"mime"
	"net/http"
	"path"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/aaronburt/j3/internal/ipc"
)

const (
	maxUploadBytes     = 10 << 20
	maxUploadNameRunes = 120
	maxUploadNameBytes = 255
	uploadDir          = "/workspace/uploads"
)

type uploadJSON struct {
	Name        string `json:"name"`
	Path        string `json:"path"`
	Size        int    `json:"size"`
	ContentType string `json:"content_type,omitempty"`
}

func uploadFileName(raw string) string {
	raw = strings.ReplaceAll(raw, "\\", "/")
	base := path.Base(raw)
	if base == "." || base == "/" || base == "" {
		return ""
	}
	var b strings.Builder
	count := 0
	for _, r := range base {
		if count >= maxUploadNameRunes {
			break
		}
		out := '_'
		if unicode.IsLetter(r) || unicode.IsDigit(r) || r == '.' || r == '-' || r == '_' {
			out = r
		}
		if b.Len()+utf8.RuneLen(out) > maxUploadNameBytes {
			break
		}
		b.WriteRune(out)
		count++
	}
	name := strings.Trim(b.String(), ".")
	if name == "" || !utf8.ValidString(name) {
		return ""
	}
	return name
}

func (s *Server) uploadFile(w http.ResponseWriter, r *http.Request) {
	if s.Agent == nil || s.Agent.Workspace == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "workspace is not available"})
		return
	}
	contentType := r.Header.Get("Content-Type")
	mediaType, _, err := mime.ParseMediaType(contentType)
	if err != nil || !strings.EqualFold(mediaType, "multipart/form-data") {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "multipart/form-data required"})
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxUploadBytes+(1<<20))
	if err := r.ParseMultipartForm(1 << 20); err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			writeJSON(w, http.StatusRequestEntityTooLarge, map[string]string{"error": "file too large"})
			return
		}
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid multipart form"})
		return
	}
	defer r.MultipartForm.RemoveAll()
	file, header, err := r.FormFile("file")
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "file field is required"})
		return
	}
	defer file.Close()
	name := uploadFileName(header.Filename)
	if name == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid file name"})
		return
	}
	data, err := io.ReadAll(io.LimitReader(file, maxUploadBytes+1))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "could not read upload"})
		return
	}
	if len(data) > maxUploadBytes {
		writeJSON(w, http.StatusRequestEntityTooLarge, map[string]string{"error": "file too large"})
		return
	}
	dest := uploadDir + "/" + name
	if err := s.Agent.Workspace.FileWrite(r.Context(), ipc.FileWriteRequest{
		Path:         dest,
		ContentBytes: data,
		CreateDirs:   true,
	}); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusCreated, uploadJSON{
		Name:        name,
		Path:        dest,
		Size:        len(data),
		ContentType: header.Header.Get("Content-Type"),
	})
}
