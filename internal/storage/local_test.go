package storage

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/iotest"

	"github.com/google/uuid"
)

func newLocal(t *testing.T) *Local {
	t.Helper()
	s, err := NewLocal(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestPaths(t *testing.T) {
	id := uuid.MustParse("11111111-2222-3333-4444-555555555555")
	if got := UploadPath(id, ".MP4"); got != "uploads/11111111-2222-3333-4444-555555555555.mp4" {
		t.Errorf("UploadPath = %q", got)
	}
	if got := OutputPath(id); got != "outputs/11111111-2222-3333-4444-555555555555.zip" {
		t.Errorf("OutputPath = %q", got)
	}
}

func TestNewLocal(t *testing.T) {
	if _, err := NewLocal(""); err == nil {
		t.Error("raiz vazia deveria falhar")
	}
	s := newLocal(t)
	for _, d := range []string{"uploads", "outputs"} {
		if info, err := os.Stat(filepath.Join(s.Root(), d)); err != nil || !info.IsDir() {
			t.Errorf("diretório %s não criado: %v", d, err)
		}
	}
	blocker := filepath.Join(t.TempDir(), "arquivo")
	if err := os.WriteFile(blocker, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := NewLocal(blocker); err == nil {
		t.Error("raiz que é um arquivo deveria falhar")
	}
}

func TestResolveRejectsTraversal(t *testing.T) {
	s := newLocal(t)
	bad := []string{
		"",
		"../fora.txt",
		"uploads/../../fora.txt",
		"/etc/passwd",
		"..",
		`uploads\..\..\fora.txt`,
	}
	for _, rel := range bad {
		if _, err := s.Resolve(rel); !errors.Is(err, ErrInvalidPath) {
			t.Errorf("Resolve(%q) erro = %v, esperado ErrInvalidPath", rel, err)
		}
	}
	got, err := s.Resolve("uploads/../outputs/x.zip")
	if err != nil {
		t.Fatalf("caminho que continua dentro da raiz deveria ser aceito: %v", err)
	}
	if want := filepath.Join(s.Root(), "outputs", "x.zip"); got != want {
		t.Errorf("Resolve = %q, esperado %q", got, want)
	}
}

func TestSaveOpenRemove(t *testing.T) {
	s := newLocal(t)
	rel := "uploads/video.mp4"

	n, err := s.Save(rel, strings.NewReader("conteúdo do vídeo"))
	if err != nil {
		t.Fatalf("Save() erro inesperado: %v", err)
	}
	if n != int64(len("conteúdo do vídeo")) {
		t.Errorf("bytes gravados = %d", n)
	}

	f, err := s.Open(rel)
	if err != nil {
		t.Fatal(err)
	}
	data, err := io.ReadAll(f)
	if cerr := f.Close(); cerr != nil {
		t.Error(cerr)
	}
	if err != nil || string(data) != "conteúdo do vídeo" {
		t.Errorf("conteúdo = %q, err = %v", data, err)
	}
	if info, err := f.Stat(); err == nil && info.Size() != n {
		t.Errorf("Stat().Size() = %d", info.Size())
	}

	if err := s.Remove(rel); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Open(rel); !errors.Is(err, ErrNotFound) {
		t.Errorf("Open() após Remove: erro = %v, esperado ErrNotFound", err)
	}
	if err := s.Remove(rel); err != nil {
		t.Errorf("remover arquivo inexistente não deveria ser erro: %v", err)
	}
}

func TestSaveOverwritesAtomically(t *testing.T) {
	s := newLocal(t)
	if _, err := s.Save("outputs/a.zip", strings.NewReader("v1")); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Save("outputs/a.zip", strings.NewReader("v2")); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(s.Root(), "outputs", "a.zip"))
	if err != nil || string(data) != "v2" {
		t.Errorf("conteúdo = %q, err = %v", data, err)
	}
}

func TestSaveReaderErrorLeavesNothing(t *testing.T) {
	s := newLocal(t)
	boom := errors.New("conexão interrompida")
	r := io.MultiReader(strings.NewReader("parte"), iotest.ErrReader(boom))

	if _, err := s.Save("uploads/v.mp4", r); !errors.Is(err, boom) {
		t.Fatalf("erro = %v, esperado o erro do reader", err)
	}
	entries, err := os.ReadDir(filepath.Join(s.Root(), "uploads"))
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Errorf("não deveria sobrar arquivo (nem temporário): %v", entries)
	}
}

func TestSaveCreatesSubdirectories(t *testing.T) {
	s := newLocal(t)
	if _, err := s.Save("outputs/sub/dir/x.zip", strings.NewReader("x")); err != nil {
		t.Fatalf("Save() em subdiretório: %v", err)
	}
}

func TestOperationsRejectTraversal(t *testing.T) {
	s := newLocal(t)
	if _, err := s.Save("../fora.txt", strings.NewReader("x")); !errors.Is(err, ErrInvalidPath) {
		t.Errorf("Save: %v", err)
	}
	if _, err := s.Open("../fora.txt"); !errors.Is(err, ErrInvalidPath) {
		t.Errorf("Open: %v", err)
	}
	if err := s.Remove("../fora.txt"); !errors.Is(err, ErrInvalidPath) {
		t.Errorf("Remove: %v", err)
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(s.Root()), "fora.txt")); !errors.Is(err, os.ErrNotExist) {
		t.Error("nada deveria ser gravado fora da raiz")
	}
}

func TestSaveDirectoryCannotBeCreated(t *testing.T) {
	s, err := NewLocal(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	// "arquivo" existe como arquivo: não dá para criar arquivo/x.mp4.
	if _, err := s.Save("arquivo", strings.NewReader("x")); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Save("arquivo/x.mp4", strings.NewReader("x")); err == nil {
		t.Error("criar diretório por cima de um arquivo deveria falhar")
	}
}

func TestSaveRenameOverDirectoryFails(t *testing.T) {
	root := t.TempDir()
	s, err := NewLocal(root)
	if err != nil {
		t.Fatal(err)
	}
	// Destino é um diretório não vazio: o rename falha e o temporário some.
	if err := os.MkdirAll(filepath.Join(root, "outputs", "x.zip", "sub"), 0o750); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Save("outputs/x.zip", strings.NewReader("conteudo")); err == nil {
		t.Fatal("renomear por cima de um diretório deveria falhar")
	}
	entries, err := os.ReadDir(filepath.Join(root, "outputs"))
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".tmp-") {
			t.Errorf("temporário não removido: %s", e.Name())
		}
	}
}

func TestRemoveAndOpenErrors(t *testing.T) {
	root := t.TempDir()
	s, err := NewLocal(root)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(root, "dir", "sub"), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := s.Remove("dir"); err == nil || errors.Is(err, ErrNotFound) {
		t.Errorf("remover diretório não vazio: erro = %v", err)
	}
	if f, err := s.Open("dir/sub"); err == nil {
		// Abrir um diretório funciona no Linux; ler dele é que falha.
		if _, rerr := f.Read(make([]byte, 1)); rerr == nil {
			t.Error("ler um diretório deveria falhar")
		}
		_ = f.Close()
	}
}
