package video

import (
	"path/filepath"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/gabriel-vasile/mimetype"
)

// allowedExtensions são as extensões aceitas no upload.
var allowedExtensions = []string{".mp4", ".avi", ".mov", ".mkv", ".wmv", ".flv", ".webm"}

// sniffLen é quanto do início do arquivo é lido para detectar o tipo.
const sniffLen = 3072

const maxNameLen = 255

// AllowedExtensions devolve as extensões aceitas, sem o ponto.
func AllowedExtensions() []string {
	out := make([]string, len(allowedExtensions))
	for i, e := range allowedExtensions {
		out[i] = strings.TrimPrefix(e, ".")
	}
	return out
}

func validExtension(name string) bool {
	return slices.Contains(allowedExtensions, strings.ToLower(filepath.Ext(name)))
}

// isVideoContent verifica os magic bytes: o tipo detectado (ou algum
// ancestral dele na hierarquia do mimetype) precisa ser video/*.
func isVideoContent(head []byte) bool {
	if len(head) == 0 {
		return false
	}
	for m := mimetype.Detect(head); m != nil; m = m.Parent() {
		if strings.HasPrefix(m.String(), "video/") {
			return true
		}
	}
	return false
}

// sanitizeName mantém só o nome base, remove caracteres de controle e
// limita a 255 bytes preservando a extensão.
func sanitizeName(name string) string {
	// Nome base tanto para "/" quanto para "\" (navegadores no Windows).
	if i := strings.LastIndexAny(name, `/\`); i >= 0 {
		name = name[i+1:]
	}
	name = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || r == utf8.RuneError {
			return -1
		}
		return r
	}, name)
	name = strings.TrimSpace(name)
	if name == "." || name == ".." {
		return ""
	}
	if len(name) <= maxNameLen {
		return name
	}
	ext := filepath.Ext(name)
	base := strings.TrimSuffix(name, ext)
	limit := maxNameLen - len(ext)
	// Corta sem quebrar um caractere UTF-8 no meio.
	for limit > 0 && !utf8.RuneStart(base[limit]) {
		limit--
	}
	return base[:limit] + ext
}
