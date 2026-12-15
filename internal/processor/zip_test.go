package processor

import (
	"archive/zip"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"testing"
)

// writeFakeFrames cria n arquivos "PNG" falsos (conteúdo arbitrário) em dir.
func writeFakeFrames(t *testing.T, dir string, n int) []string {
	t.Helper()
	if err := os.MkdirAll(dir, 0o750); err != nil {
		t.Fatal(err)
	}
	files := make([]string, 0, n)
	for i := 1; i <= n; i++ {
		p := filepath.Join(dir, frameName(i))
		if err := os.WriteFile(p, []byte("fake-png-"+frameName(i)), 0o600); err != nil {
			t.Fatal(err)
		}
		files = append(files, p)
	}
	return files
}

func frameName(i int) string {
	return fmt.Sprintf(framePattern, i)
}

func TestCreateZip(t *testing.T) {
	dir := t.TempDir()
	files := writeFakeFrames(t, filepath.Join(dir, "frames"), 3)
	zipPath := filepath.Join(dir, "out.zip")

	if err := CreateZip(files, zipPath); err != nil {
		t.Fatalf("CreateZip() erro inesperado: %v", err)
	}

	zr, err := zip.OpenReader(zipPath)
	if err != nil {
		t.Fatalf("abrir ZIP gerado: %v", err)
	}
	defer func() {
		if err := zr.Close(); err != nil {
			t.Errorf("fechar ZIP: %v", err)
		}
	}()

	if len(zr.File) != 3 {
		t.Fatalf("ZIP com %d arquivos, esperado 3", len(zr.File))
	}
	for i, f := range zr.File {
		wantName := frameName(i + 1)
		if f.Name != wantName {
			t.Errorf("arquivo %d = %q, esperado %q (só o nome base)", i, f.Name, wantName)
		}
		if f.Method != zip.Deflate {
			t.Errorf("arquivo %q com método %d, esperado Deflate", f.Name, f.Method)
		}
		rc, err := f.Open()
		if err != nil {
			t.Fatalf("abrir %q no ZIP: %v", f.Name, err)
		}
		content, err := io.ReadAll(rc)
		if cerr := rc.Close(); cerr != nil {
			t.Errorf("fechar %q: %v", f.Name, cerr)
		}
		if err != nil {
			t.Fatalf("ler %q: %v", f.Name, err)
		}
		if string(content) != "fake-png-"+wantName {
			t.Errorf("conteúdo de %q = %q", f.Name, content)
		}
	}
}

func TestCreateZipNoFiles(t *testing.T) {
	zipPath := filepath.Join(t.TempDir(), "out.zip")
	if err := CreateZip(nil, zipPath); err == nil {
		t.Fatal("CreateZip() sem arquivos deveria retornar erro")
	}
	if _, err := os.Stat(zipPath); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("nenhum ZIP deveria ter sido criado (stat err = %v)", err)
	}
}

func TestCreateZipMissingFileRemovesPartialZip(t *testing.T) {
	dir := t.TempDir()
	files := writeFakeFrames(t, dir, 1)
	files = append(files, filepath.Join(dir, "nao_existe.png"))
	zipPath := filepath.Join(dir, "out.zip")

	err := CreateZip(files, zipPath)
	if err == nil {
		t.Fatal("CreateZip() deveria falhar com arquivo inexistente")
	}
	if !errors.Is(err, os.ErrNotExist) {
		t.Errorf("erro deveria envolver os.ErrNotExist, obtido: %v", err)
	}
	if _, statErr := os.Stat(zipPath); !errors.Is(statErr, os.ErrNotExist) {
		t.Errorf("ZIP parcial deveria ter sido removido (stat err = %v)", statErr)
	}
}

func TestCreateZipInvalidDestination(t *testing.T) {
	dir := t.TempDir()
	files := writeFakeFrames(t, dir, 1)
	zipPath := filepath.Join(dir, "diretorio_inexistente", "out.zip")

	if err := CreateZip(files, zipPath); err == nil {
		t.Fatal("CreateZip() deveria falhar com destino inválido")
	}
}

func TestRemoveIfExists(t *testing.T) {
	dir := t.TempDir()
	if err := removeIfExists(filepath.Join(dir, "nao-existe.zip")); err != nil {
		t.Errorf("arquivo inexistente não é erro: %v", err)
	}
	// Diretório não vazio: os.Remove falha e o erro é devolvido.
	busy := filepath.Join(dir, "ocupado")
	if err := os.MkdirAll(filepath.Join(busy, "sub"), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := removeIfExists(busy); err == nil {
		t.Error("remover diretório não vazio deveria falhar")
	}
}

func TestAddFileToZipDirectoryEntry(t *testing.T) {
	// Um diretório no lugar de um frame: abre, mas a cópia falha.
	dir := t.TempDir()
	zipPath := filepath.Join(dir, "out.zip")
	frameDir := filepath.Join(dir, "frame_0001.png")
	if err := os.Mkdir(frameDir, 0o750); err != nil {
		t.Fatal(err)
	}
	if err := CreateZip([]string{frameDir}, zipPath); err == nil {
		t.Error("diretório no lugar do frame deveria falhar")
	}
	if _, err := os.Stat(zipPath); !os.IsNotExist(err) {
		t.Errorf("ZIP parcial deveria ser removido: %v", err)
	}
}
