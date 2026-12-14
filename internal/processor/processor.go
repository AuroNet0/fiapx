// Package processor extrai frames de vídeos e os empacota em um arquivo ZIP.
package processor

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/google/uuid"
)

// Erros que permitem ao chamador classificar a falha.
var (
	ErrTimeout    = errors.New("tempo limite da extração de frames excedido")
	ErrExtraction = errors.New("falha na extração de frames")
	ErrNoFrames   = errors.New("nenhum frame foi extraído do vídeo")
)

// FrameExtractor extrai frames de um vídeo para um diretório e devolve os
// caminhos dos arquivos gerados, em ordem.
type FrameExtractor interface {
	ExtractFrames(ctx context.Context, videoPath, outputDir string) ([]string, error)
}

// Result descreve o resultado de um processamento bem-sucedido.
type Result struct {
	FrameCount int
	ZipPath    string
}

// Processor coordena um job: extrai os frames num diretório temporário
// exclusivo do job, gera o ZIP e limpa os arquivos temporários.
type Processor struct {
	extractor FrameExtractor
	workDir   string
}

// New cria um Processor. workDir é a raiz dos diretórios temporários.
func New(extractor FrameExtractor, workDir string) (*Processor, error) {
	if extractor == nil {
		return nil, errors.New("processor: extractor nulo")
	}
	if workDir == "" {
		return nil, errors.New("processor: diretório de trabalho vazio")
	}
	return &Processor{extractor: extractor, workDir: workDir}, nil
}

// Process processa o vídeo do job jobID e grava o ZIP com os frames em zipPath.
// Cada job usa um diretório temporário próprio (workDir/<jobID>), o que permite
// processar vários vídeos em paralelo sem conflito.
func (p *Processor) Process(ctx context.Context, jobID uuid.UUID, videoPath, zipPath string) (result Result, err error) {
	if jobID == uuid.Nil {
		return Result{}, errors.New("processor: jobID vazio")
	}

	tempDir := filepath.Join(p.workDir, jobID.String())
	defer func() {
		if rmErr := os.RemoveAll(tempDir); rmErr != nil {
			err = errors.Join(err, fmt.Errorf("remover diretório temporário: %w", rmErr))
		}
	}()

	frames, err := p.extractor.ExtractFrames(ctx, videoPath, tempDir)
	if err != nil {
		return Result{}, err
	}

	if err := os.MkdirAll(filepath.Dir(zipPath), 0o755); err != nil {
		return Result{}, fmt.Errorf("criar diretório do ZIP: %w", err)
	}
	if err := CreateZip(frames, zipPath); err != nil {
		return Result{}, err
	}

	return Result{FrameCount: len(frames), ZipPath: zipPath}, nil
}
