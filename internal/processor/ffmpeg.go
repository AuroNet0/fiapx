package processor

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"time"
)

// framePattern é o padrão de nome dos frames gerados pelo ffmpeg.
const framePattern = "frame_%04d.png"

// maxOutputInError limita quanto da saída do ffmpeg vai para a mensagem de
// erro (que é destinada ao log, nunca ao cliente).
const maxOutputInError = 2048

// CommandRunner executa um comando externo e devolve a saída combinada
// (stdout + stderr). Existe para permitir testes sem o ffmpeg instalado.
type CommandRunner func(ctx context.Context, name string, args ...string) ([]byte, error)

// execWaitDelay limita quanto ExecRunner espera os pipes de saída fecharem
// depois que o contexto mata o processo: um processo filho que herdou os pipes
// não deixa a chamada presa além disso.
const execWaitDelay = 2 * time.Second

// ExecRunner é o CommandRunner real, baseado em exec.CommandContext.
func ExecRunner(ctx context.Context, name string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, name, args...) //nolint:gosec // binário vem da configuração (FFMPEG_PATH) e os argumentos são montados pelo código, sem shell
	cmd.WaitDelay = execWaitDelay
	return cmd.CombinedOutput()
}

var _ FrameExtractor = (*FFmpegExtractor)(nil)

// FFmpegExtractor implementa FrameExtractor usando o binário do ffmpeg.
type FFmpegExtractor struct {
	path    string
	fps     int
	timeout time.Duration
	run     CommandRunner
}

// NewFFmpegExtractor cria um extrator. path é o caminho do binário do ffmpeg,
// fps a quantidade de frames extraídos por segundo de vídeo e timeout o tempo
// máximo de uma extração. Se run for nil, usa ExecRunner.
func NewFFmpegExtractor(path string, fps int, timeout time.Duration, run CommandRunner) (*FFmpegExtractor, error) {
	if path == "" {
		return nil, errors.New("processor: caminho do ffmpeg vazio")
	}
	if fps <= 0 {
		return nil, fmt.Errorf("processor: fps deve ser maior que zero: %d", fps)
	}
	if timeout <= 0 {
		return nil, fmt.Errorf("processor: timeout deve ser maior que zero: %s", timeout)
	}
	if run == nil {
		run = ExecRunner
	}
	return &FFmpegExtractor{path: path, fps: fps, timeout: timeout, run: run}, nil
}

// ExtractFrames extrai os frames de videoPath como PNG em outputDir.
func (e *FFmpegExtractor) ExtractFrames(ctx context.Context, videoPath, outputDir string) ([]string, error) {
	if err := os.MkdirAll(outputDir, 0o750); err != nil {
		return nil, fmt.Errorf("criar diretório de frames: %w", err)
	}

	ctx, cancel := context.WithTimeout(ctx, e.timeout)
	defer cancel()

	args := []string{
		"-nostdin",
		"-hide_banner",
		"-loglevel", "error",
		"-i", videoPath,
		"-vf", "fps=" + strconv.Itoa(e.fps),
		"-y",
		filepath.Join(outputDir, framePattern),
	}

	output, err := e.run(ctx, e.path, args...)
	if err != nil {
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return nil, fmt.Errorf("%w após %s", ErrTimeout, e.timeout)
		}
		if ctxErr := ctx.Err(); ctxErr != nil {
			return nil, fmt.Errorf("extração cancelada: %w", ctxErr)
		}
		return nil, fmt.Errorf("%w: %w: %s", ErrExtraction, err, truncate(output, maxOutputInError))
	}

	frames, err := filepath.Glob(filepath.Join(outputDir, "frame_*.png"))
	if err != nil {
		return nil, fmt.Errorf("listar frames: %w", err)
	}
	if len(frames) == 0 {
		return nil, ErrNoFrames
	}
	sort.Strings(frames)
	return frames, nil
}

func truncate(b []byte, limit int) string {
	if len(b) <= limit {
		return string(b)
	}
	return string(b[:limit]) + "...(truncado)"
}
