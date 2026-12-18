package llm

import "testing"

func TestIsAllowedImageMIME(t *testing.T) {
	allowed := []string{"image/png", "image/jpeg", "image/webp", "image/gif", "IMAGE/PNG"}
	for _, m := range allowed {
		if !IsAllowedImageMIME(m) {
			t.Errorf("expected %q allowed", m)
		}
	}
	denied := []string{"image/svg+xml", "text/html", "application/pdf", ""}
	for _, m := range denied {
		if IsAllowedImageMIME(m) {
			t.Errorf("expected %q denied", m)
		}
	}
}

func TestAudioFormatFromFile(t *testing.T) {
	cases := []struct {
		file, mime, want string
	}{
		{"clip.mp3", "", "mp3"},
		{"clip.bin", "audio/wav", "wav"},
		{"note.m4a", "application/octet-stream", "m4a"},
		{"voice.webm", "audio/webm", "webm"},
		{"doc.pdf", "application/pdf", ""},
	}
	for _, tc := range cases {
		if got := AudioFormatFromFile(tc.file, tc.mime); got != tc.want {
			t.Errorf("AudioFormatFromFile(%q, %q) = %q, want %q", tc.file, tc.mime, got, tc.want)
		}
	}
}
