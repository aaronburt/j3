package server

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"io"
	"mime"
	"net/http"
	"path"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/aaronburt/j3/internal/agent"
	"github.com/aaronburt/j3/internal/ipc"
)

const (
	maxUploadBytes     = 10 << 20
	maxUploadNameRunes = 120
	maxUploadNameBytes = 255
	uploadDir          = "/workspace/uploads"
)

func validateAttachments(in []agent.Attachment) ([]agent.Attachment, error) {
	if len(in) == 0 {
		return nil, nil
	}
	if len(in) > agent.MaxAttachments {
		return nil, errors.New("too many attachments")
	}
	prefix := uploadDir + "/"
	out := make([]agent.Attachment, 0, len(in))
	for _, att := range in {
		if !strings.HasPrefix(att.Path, prefix) {
			return nil, errors.New("invalid attachment path")
		}
		stored := strings.TrimPrefix(att.Path, prefix)
		if !validStoredUploadName(stored) {
			return nil, errors.New("invalid attachment path")
		}
		name := uploadFileName(att.Name)
		if name == "" {
			name = stored
		}
		out = append(out, agent.Attachment{
			Name:        name,
			Path:        prefix + stored,
			ContentType: strings.TrimSpace(att.ContentType),
		})
	}
	return out, nil
}

var safeInlineMediaTypes = map[string]struct{}{
	"image/png":  {},
	"image/jpeg": {},
	"image/webp": {},
	"image/gif":  {},
	"audio/mpeg": {},
	"audio/wav":  {},
	"audio/ogg":  {},
	"audio/mp4":  {},
	"audio/webm": {},
	"audio/flac": {},
}

func sniffMediaContentType(name string, data []byte) string {
	detected := http.DetectContentType(data)
	mediaType, _, err := mime.ParseMediaType(detected)
	if err == nil {
		mediaType = strings.ToLower(mediaType)
	} else {
		mediaType = ""
	}
	if _, ok := safeInlineMediaTypes[mediaType]; ok {
		return mediaType
	}
	if mediaType != "application/octet-stream" {
		return ""
	}
	switch strings.ToLower(path.Ext(name)) {
	case ".mp3":
		return "audio/mpeg"
	case ".wav":
		return "audio/wav"
	case ".ogg":
		return "audio/ogg"
	case ".m4a", ".mp4":
		return "audio/mp4"
	case ".webm":
		return "audio/webm"
	case ".flac":
		return "audio/flac"
	case ".webp":
		return "image/webp"
	}
	return ""
}

func storedUploadName(name string) string {
	var b [4]byte
	rand.Read(b[:])
	prefix := hex.EncodeToString(b[:]) + "-"
	maxBase := maxUploadNameBytes - len(prefix)
	if len(name) > maxBase {
		name = name[:maxBase]
		for len(name) > 0 && !utf8.ValidString(name) {
			name = name[:len(name)-1]
		}
		name = strings.Trim(name, ".")
		if name == "" {
			name = "file"
		}
	}
	return prefix + name
}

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

func validStoredUploadName(name string) bool {
	if name == "" || strings.ContainsAny(name, `/\`) || strings.Contains(name, "..") {
		return false
	}
	return uploadFileName(name) == name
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
	dest := uploadDir + "/" + storedUploadName(name)
	if err := s.Agent.Workspace.FileWrite(r.Context(), ipc.FileWriteRequest{
		Path:         dest,
		ContentBytes: data,
		CreateDirs:   true,
	}); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	ct := header.Header.Get("Content-Type")
	if safe := sniffMediaContentType(name, data); safe != "" {
		ct = safe
	}
	writeJSON(w, http.StatusCreated, uploadJSON{
		Name:        name,
		Path:        dest,
		Size:        len(data),
		ContentType: ct,
	})
}

func (s *Server) getUpload(w http.ResponseWriter, r *http.Request) {
	if s.Agent == nil || s.Agent.Workspace == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "workspace is not available"})
		return
	}
	name := r.PathValue("name")
	if !validStoredUploadName(name) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid file name"})
		return
	}
	data, err := s.Agent.Workspace.FileReadBytes(r.Context(), ipc.FileReadBytesRequest{
		Path:     uploadDir + "/" + name,
		MaxBytes: maxUploadBytes,
	})
	if err != nil {
		status := http.StatusInternalServerError
		if strings.Contains(strings.ToLower(err.Error()), "no such file") || strings.Contains(strings.ToLower(err.Error()), "not found") {
			status = http.StatusNotFound
		}
		writeJSON(w, status, map[string]string{"error": err.Error()})
		return
	}
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "private, max-age=300")
	if safe := sniffMediaContentType(name, data); safe != "" {
		w.Header().Set("Content-Type", safe)
		w.Header().Set("Content-Disposition", `inline; filename="`+name+`"`)
	} else if isHTMLUpload(name, data) {
		// Agent-produced HTML is untrusted: the CSP sandbox gives it an opaque
		// origin and blocks all network access, even if opened top-level.
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Content-Security-Policy", htmlUploadCSP)
		w.Header().Set("Content-Disposition", `inline; filename="`+name+`"`)
		if r.URL.Query().Get("embed") == "1" {
			// Inline chat frames are opaque-origin, so the parent cannot measure
			// them; append a tiny script (allowed by the CSP) that reports height.
			data = append(data, htmlEmbedScript...)
		}
	} else {
		w.Header().Set("Content-Type", "application/octet-stream")
		w.Header().Set("Content-Disposition", `attachment; filename="`+name+`"`)
	}
	w.Header().Set("Content-Length", strconv.Itoa(len(data)))
	w.WriteHeader(http.StatusOK)
	w.Write(data)
}

// htmlEmbedScript reports the document height to the embedding chat so the
// inline frame can size to its content. It carries no data beyond a number.
const htmlEmbedScript = "\n<script>(function(){function r(){var b=document.body,d=document.documentElement;" +
	"var h=Math.max(b?b.scrollHeight:0,d.offsetHeight);parent.postMessage({jammyFrameHeight:h},\"*\")}" +
	"addEventListener(\"load\",r);addEventListener(\"resize\",r);" +
	"if(window.ResizeObserver){new ResizeObserver(r).observe(document.documentElement)}r()})()</script>\n"

const htmlUploadCSP = "sandbox allow-scripts; default-src 'none'; img-src data: blob:; font-src data:; media-src data: blob:; style-src 'unsafe-inline'; script-src 'unsafe-inline'; connect-src 'none'; form-action 'none'; base-uri 'none'"

func isHTMLUpload(name string, data []byte) bool {
	switch strings.ToLower(path.Ext(name)) {
	case ".html", ".htm":
		return strings.HasPrefix(http.DetectContentType(data), "text/")
	}
	return false
}
