package processor

import (
	"archive/zip"
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/google/uuid"
)

// fakeExtractor implementa FrameExtractor gravando PNGs falsos.
type fakeExtractor struct {
	frames    int
	err       error
	gotVideo  string
	gotOutDir string
}

func (f *fakeExtractor) ExtractFrames(_ context.Context, videoPath, outputDir string) ([]string, error) {
	f.gotVideo = videoPath
	f.gotOutDir = outputDir
	if f.err != nil {
		return nil, f.err
	}
	files := make([]string, 0, f.frames)
	if err := os.MkdirAll(outputDir, 0o755); err != nil {
		return nil, err
	}
	for i := 1; i <= f.frames; i++ {
		p := filepath.Join(outputDir, frameName(i))
		if err := os.WriteFile(p, []byte("png"), 0o644); err != nil {
			return nil, err
		}
		files = append(files, p)
	}
	return files, nil
}

func TestNewValidation(t *testing.T) {
	if _, err := New(nil, t.TempDir()); err == nil {
		t.Error("New() com extractor nil deveria falhar")
	}
	if _, err := New(&fakeExtractor{}, ""); err == nil {
		t.Error("New() com workDir vazio deveria falhar")
	}
}

func TestProcessSuccess(t *testing.T) {
	root := t.TempDir()
	workDir := filepath.Join(root, "tmp")
	zipPath := filepath.Join(root, "outputs", "sub", "frames.zip")
	fake := &fakeExtractor{frames: 4}
	p, err := New(fake, workDir)
	if err != nil {
		t.Fatal(err)
	}
	jobID := uuid.New()

	res, err := p.Process(context.Background(), jobID, "video.mp4", zipPath)
	if err != nil {
		t.Fatalf("Process() erro inesperado: %v", err)
	}

	if res.FrameCount != 4 || res.ZipPath != zipPath {
		t.Errorf("resultado = %+v", res)
	}
	if fake.gotVideo != "video.mp4" {
		t.Errorf("vídeo repassado = %q", fake.gotVideo)
	}
	if want := filepath.Join(workDir, jobID.String()); fake.gotOutDir != want {
		t.Errorf("diretório temporário = %q, esperado %q", fake.gotOutDir, want)
	}
	if _, err := os.Stat(fake.gotOutDir); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("diretório temporário deveria ter sido removido (stat err = %v)", err)
	}

	zr, err := zip.OpenReader(zipPath)
	if err != nil {
		t.Fatalf("abrir ZIP: %v", err)
	}
	defer func() {
		if err := zr.Close(); err != nil {
			t.Errorf("fechar ZIP: %v", err)
		}
	}()
	if len(zr.File) != 4 {
		t.Errorf("ZIP com %d arquivos, esperado 4", len(zr.File))
	}
}

func TestProcessJobsUseSeparateDirs(t *testing.T) {
	root := t.TempDir()
	fake := &fakeExtractor{frames: 1}
	p, err := New(fake, filepath.Join(root, "tmp"))
	if err != nil {
		t.Fatal(err)
	}

	if _, err := p.Process(context.Background(), uuid.New(), "a.mp4", filepath.Join(root, "a.zip")); err != nil {
		t.Fatal(err)
	}
	first := fake.gotOutDir
	if _, err := p.Process(context.Background(), uuid.New(), "b.mp4", filepath.Join(root, "b.zip")); err != nil {
		t.Fatal(err)
	}
	if first == fake.gotOutDir {
		t.Errorf("jobs diferentes usaram o mesmo diretório temporário: %q", first)
	}
}

func TestProcessExtractorError(t *testing.T) {
	root := t.TempDir()
	fake := &fakeExtractor{err: ErrNoFrames}
	p, err := New(fake, filepath.Join(root, "tmp"))
	if err != nil {
		t.Fatal(err)
	}
	zipPath := filepath.Join(root, "frames.zip")

	_, err = p.Process(context.Background(), uuid.New(), "video.mp4", zipPath)
	if !errors.Is(err, ErrNoFrames) {
		t.Fatalf("erro = %v, esperado ErrNoFrames", err)
	}
	if _, statErr := os.Stat(zipPath); !errors.Is(statErr, os.ErrNotExist) {
		t.Error("nenhum ZIP deveria ter sido criado")
	}
}

func TestProcessNilJobID(t *testing.T) {
	p, err := New(&fakeExtractor{frames: 1}, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.Process(context.Background(), uuid.Nil, "v.mp4", filepath.Join(t.TempDir(), "x.zip")); err == nil {
		t.Error("Process() com jobID vazio deveria falhar")
	}
}

func TestProcessInvalidZipDir(t *testing.T) {
	root := t.TempDir()
	blocker := filepath.Join(root, "arquivo")
	if err := os.WriteFile(blocker, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	p, err := New(&fakeExtractor{frames: 1}, filepath.Join(root, "tmp"))
	if err != nil {
		t.Fatal(err)
	}

	if _, err := p.Process(context.Background(), uuid.New(), "v.mp4", filepath.Join(blocker, "x.zip")); err == nil {
		t.Error("Process() deveria falhar quando o diretório do ZIP não pode ser criado")
	}
}
