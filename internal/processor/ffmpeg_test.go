package processor

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// fakeRunner simula o ffmpeg: registra a chamada e cria `frames` PNGs falsos no
// diretório do padrão de saída (último argumento).
type fakeRunner struct {
	frames int
	output []byte
	err    error
	name   string
	args   []string
	calls  int
}

func (f *fakeRunner) run(_ context.Context, name string, args ...string) ([]byte, error) {
	f.calls++
	f.name = name
	f.args = args
	if f.err != nil {
		return f.output, f.err
	}
	outDir := filepath.Dir(args[len(args)-1])
	for i := 1; i <= f.frames; i++ {
		if err := os.WriteFile(filepath.Join(outDir, frameName(i)), []byte("png"), 0o644); err != nil {
			return nil, err
		}
	}
	return f.output, nil
}

func newTestExtractor(t *testing.T, run CommandRunner, timeout time.Duration) *FFmpegExtractor {
	t.Helper()
	e, err := NewFFmpegExtractor("ffmpeg-bin", 1, timeout, run)
	if err != nil {
		t.Fatalf("NewFFmpegExtractor() erro inesperado: %v", err)
	}
	return e
}

func TestNewFFmpegExtractorValidation(t *testing.T) {
	tests := []struct {
		name    string
		path    string
		fps     int
		timeout time.Duration
	}{
		{"caminho vazio", "", 1, time.Second},
		{"fps zero", "ffmpeg", 0, time.Second},
		{"timeout zero", "ffmpeg", 1, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := NewFFmpegExtractor(tt.path, tt.fps, tt.timeout, nil); err == nil {
				t.Error("deveria retornar erro")
			}
		})
	}
}

func TestNewFFmpegExtractorDefaultRunner(t *testing.T) {
	e, err := NewFFmpegExtractor("ffmpeg", 1, time.Second, nil)
	if err != nil {
		t.Fatalf("erro inesperado: %v", err)
	}
	if e.run == nil {
		t.Error("runner padrão não deveria ser nil")
	}
}

func TestExtractFramesSuccess(t *testing.T) {
	fake := &fakeRunner{frames: 3}
	e, err := NewFFmpegExtractor("ffmpeg-bin", 2, time.Minute, fake.run)
	if err != nil {
		t.Fatal(err)
	}
	outDir := filepath.Join(t.TempDir(), "frames")

	frames, err := e.ExtractFrames(context.Background(), "video.mp4", outDir)
	if err != nil {
		t.Fatalf("ExtractFrames() erro inesperado: %v", err)
	}

	if len(frames) != 3 {
		t.Fatalf("obtidos %d frames, esperado 3", len(frames))
	}
	if !slices.IsSorted(frames) {
		t.Errorf("frames deveriam estar ordenados: %v", frames)
	}
	if fake.name != "ffmpeg-bin" {
		t.Errorf("binário = %q, esperado ffmpeg-bin", fake.name)
	}
	wantArgs := []string{
		"-nostdin", "-hide_banner", "-loglevel", "error",
		"-i", "video.mp4",
		"-vf", "fps=2",
		"-y",
		filepath.Join(outDir, framePattern),
	}
	if !slices.Equal(fake.args, wantArgs) {
		t.Errorf("args =\n%v\nesperado\n%v", fake.args, wantArgs)
	}
}

func TestExtractFramesCommandFailure(t *testing.T) {
	fake := &fakeRunner{err: errors.New("exit status 1"), output: []byte("Invalid data found when processing input")}
	e := newTestExtractor(t, fake.run, time.Minute)

	_, err := e.ExtractFrames(context.Background(), "video.mp4", t.TempDir())
	if !errors.Is(err, ErrExtraction) {
		t.Fatalf("erro = %v, esperado ErrExtraction", err)
	}
	if !strings.Contains(err.Error(), "Invalid data found") {
		t.Errorf("erro deveria incluir a saída do ffmpeg para o log: %v", err)
	}
}

func TestExtractFramesTruncatesLongOutput(t *testing.T) {
	fake := &fakeRunner{err: errors.New("exit status 1"), output: []byte(strings.Repeat("x", maxOutputInError*2))}
	e := newTestExtractor(t, fake.run, time.Minute)

	_, err := e.ExtractFrames(context.Background(), "video.mp4", t.TempDir())
	if err == nil {
		t.Fatal("deveria retornar erro")
	}
	if !strings.Contains(err.Error(), "(truncado)") || len(err.Error()) > maxOutputInError+200 {
		t.Errorf("saída deveria ser truncada, tamanho da mensagem = %d", len(err.Error()))
	}
}

func TestExtractFramesNoFrames(t *testing.T) {
	fake := &fakeRunner{frames: 0}
	e := newTestExtractor(t, fake.run, time.Minute)

	_, err := e.ExtractFrames(context.Background(), "video.mp4", t.TempDir())
	if !errors.Is(err, ErrNoFrames) {
		t.Fatalf("erro = %v, esperado ErrNoFrames", err)
	}
}

func TestExtractFramesTimeout(t *testing.T) {
	blocking := func(ctx context.Context, _ string, _ ...string) ([]byte, error) {
		<-ctx.Done()
		return nil, errors.New("signal: killed")
	}
	e := newTestExtractor(t, blocking, 20*time.Millisecond)

	_, err := e.ExtractFrames(context.Background(), "video.mp4", t.TempDir())
	if !errors.Is(err, ErrTimeout) {
		t.Fatalf("erro = %v, esperado ErrTimeout", err)
	}
}

func TestExtractFramesParentCancelled(t *testing.T) {
	blocking := func(ctx context.Context, _ string, _ ...string) ([]byte, error) {
		<-ctx.Done()
		return nil, errors.New("signal: killed")
	}
	e := newTestExtractor(t, blocking, time.Minute)

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	_, err := e.ExtractFrames(ctx, "video.mp4", t.TempDir())
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("erro = %v, esperado context.Canceled", err)
	}
	if errors.Is(err, ErrTimeout) {
		t.Error("cancelamento não deveria ser reportado como timeout")
	}
}

func TestExtractFramesInvalidOutputDir(t *testing.T) {
	// Um arquivo comum no lugar do diretório impede o MkdirAll.
	file := filepath.Join(t.TempDir(), "arquivo")
	if err := os.WriteFile(file, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	fake := &fakeRunner{frames: 1}
	e := newTestExtractor(t, fake.run, time.Minute)

	if _, err := e.ExtractFrames(context.Background(), "video.mp4", filepath.Join(file, "frames")); err == nil {
		t.Fatal("deveria falhar ao criar o diretório de saída")
	}
	if fake.calls != 0 {
		t.Error("ffmpeg não deveria ser chamado")
	}
}

// TestFFmpegIntegration usa o ffmpeg real, se estiver instalado, para gerar um
// vídeo sintético de 3 segundos e extrair os frames.
func TestFFmpegIntegration(t *testing.T) {
	if testing.Short() {
		t.Skip("teste de integração ignorado em modo -short")
	}
	bin, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("ffmpeg não instalado")
	}

	dir := t.TempDir()
	video := filepath.Join(dir, "teste.mp4")
	gen := exec.Command(bin, "-nostdin", "-loglevel", "error",
		"-f", "lavfi", "-i", "testsrc=duration=3:size=160x120:rate=10", "-y", video)
	if out, err := gen.CombinedOutput(); err != nil {
		t.Fatalf("gerar vídeo de teste: %v: %s", err, out)
	}

	e, err := NewFFmpegExtractor(bin, 1, time.Minute, nil)
	if err != nil {
		t.Fatal(err)
	}
	frames, err := e.ExtractFrames(context.Background(), video, filepath.Join(dir, "frames"))
	if err != nil {
		t.Fatalf("ExtractFrames() erro inesperado: %v", err)
	}
	if len(frames) < 3 {
		t.Errorf("obtidos %d frames, esperado ao menos 3", len(frames))
	}
}
