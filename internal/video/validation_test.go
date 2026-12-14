package video

import (
	"strings"
	"testing"
	"unicode/utf8"
)

func TestValidExtension(t *testing.T) {
	for _, name := range []string{"a.mp4", "a.AVI", "a.mov", "a.mkv", "a.wmv", "a.flv", "a.webm", "x.y.MP4"} {
		if !validExtension(name) {
			t.Errorf("%s deveria ser aceito", name)
		}
	}
	for _, name := range []string{"a.txt", "a", "a.mp4.exe", "mp4", ".mp4x"} {
		if validExtension(name) {
			t.Errorf("%s deveria ser recusado", name)
		}
	}
}

func TestIsVideoContent(t *testing.T) {
	if !isVideoContent(mp4Header) {
		t.Error("cabeçalho MP4 deveria ser vídeo")
	}
	webm := []byte("\x1a\x45\xdf\xa3\x9f\x42\x86\x81\x01\x42\xf7\x81\x01\x42\xf2\x81\x04\x42\xf3\x81\x08\x42\x82\x84webm")
	if !isVideoContent(webm) {
		t.Error("cabeçalho WebM deveria ser vídeo")
	}
	for _, c := range [][]byte{nil, []byte("texto"), []byte("%PDF-1.7"), []byte("PK\x03\x04")} {
		if isVideoContent(c) {
			t.Errorf("%q não deveria ser vídeo", c)
		}
	}
}

func TestSanitizeName(t *testing.T) {
	tests := map[string]string{
		"video.mp4":                "video.mp4",
		"/tmp/../../etc/video.mp4": "video.mp4",
		`C:\Users\maria\video.mp4`: "video.mp4",
		"vi\x00de\r\no\x1b.mp4":    "video.mp4",
		"  espaços.mp4  ":          "espaços.mp4",
		"..":                       "",
		"pasta/":                   "",
		"inv\xffalido.mp4":         "invalido.mp4",
	}
	for in, want := range tests {
		if got := sanitizeName(in); got != want {
			t.Errorf("sanitizeName(%q) = %q, esperado %q", in, got, want)
		}
	}

	long := strings.Repeat("á", 300) + ".mp4"
	got := sanitizeName(long)
	if len(got) > maxNameLen || !strings.HasSuffix(got, ".mp4") || !utf8.ValidString(got) {
		t.Errorf("nome longo: %d bytes, válido=%v, sufixo=%q", len(got), utf8.ValidString(got), got[len(got)-4:])
	}
}

func TestAllowedExtensions(t *testing.T) {
	if got := strings.Join(AllowedExtensions(), ","); got != "mp4,avi,mov,mkv,wmv,flv,webm" {
		t.Errorf("AllowedExtensions = %s", got)
	}
}
