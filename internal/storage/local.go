// Package storage guarda os vídeos enviados e os ZIPs gerados. A implementação
// atual usa um diretório local (o volume compartilhado entre api e worker).
//
// Todos os caminhos expostos são RELATIVOS à raiz (DATA_DIR) e usam "/" como
// separador; é isso que vai para o banco.
package storage

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"

	"github.com/google/uuid"
)

const (
	uploadsDir = "uploads"
	outputsDir = "outputs"
)

// ErrInvalidPath indica um caminho fora da raiz do storage (path traversal),
// absoluto ou vazio.
var ErrInvalidPath = errors.New("storage: caminho inválido")

// ErrNotFound indica que o arquivo não existe.
var ErrNotFound = errors.New("storage: arquivo não encontrado")

// File é um arquivo aberto para leitura.
type File interface {
	io.ReadSeekCloser
	Stat() (fs.FileInfo, error)
}

// UploadPath é o caminho relativo do vídeo enviado: uploads/<id><ext>.
func UploadPath(id uuid.UUID, ext string) string {
	return path.Join(uploadsDir, id.String()+strings.ToLower(ext))
}

// OutputPath é o caminho relativo do ZIP de frames: outputs/<id>.zip.
func OutputPath(id uuid.UUID) string {
	return path.Join(outputsDir, id.String()+".zip")
}

// Local implementa o storage num diretório do sistema de arquivos.
type Local struct {
	root string
}

// NewLocal prepara a raiz (cria uploads/ e outputs/ se necessário).
func NewLocal(root string) (*Local, error) {
	if root == "" {
		return nil, errors.New("storage: diretório raiz vazio")
	}
	abs, err := filepath.Abs(root)
	if err != nil {
		return nil, fmt.Errorf("storage: resolver raiz: %w", err)
	}
	for _, dir := range []string{uploadsDir, outputsDir} {
		if err := os.MkdirAll(filepath.Join(abs, dir), 0o750); err != nil {
			return nil, fmt.Errorf("storage: criar %s: %w", dir, err)
		}
	}
	return &Local{root: abs}, nil
}

// Root devolve o caminho absoluto da raiz.
func (s *Local) Root() string { return s.root }

// Resolve converte um caminho relativo no caminho absoluto dentro da raiz,
// recusando caminhos absolutos ou que saiam da raiz (ex.: "../x").
func (s *Local) Resolve(rel string) (string, error) {
	if rel == "" || strings.ContainsRune(rel, '\\') {
		return "", fmt.Errorf("%w: %q", ErrInvalidPath, rel)
	}
	native := filepath.FromSlash(rel)
	if !filepath.IsLocal(native) {
		return "", fmt.Errorf("%w: %q", ErrInvalidPath, rel)
	}
	return filepath.Join(s.root, native), nil
}

// Save grava o conteúdo de r em rel de forma atômica: escreve num arquivo
// temporário no mesmo diretório e renomeia ao final. Em caso de erro o
// temporário é removido e nada aparece em rel. Devolve os bytes gravados.
func (s *Local) Save(rel string, r io.Reader) (written int64, err error) {
	dst, err := s.Resolve(rel)
	if err != nil {
		return 0, err
	}
	dir := filepath.Dir(dst)
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return 0, fmt.Errorf("storage: criar diretório: %w", err)
	}

	tmp, err := os.CreateTemp(dir, ".tmp-"+filepath.Base(dst)+"-*")
	if err != nil {
		return 0, fmt.Errorf("storage: criar temporário: %w", err)
	}
	tmpName := tmp.Name()
	defer func() {
		if err != nil {
			if rmErr := os.Remove(tmpName); rmErr != nil && !errors.Is(rmErr, fs.ErrNotExist) {
				err = errors.Join(err, fmt.Errorf("storage: remover temporário: %w", rmErr))
			}
		}
	}()

	written, err = io.Copy(tmp, r)
	if err != nil {
		return 0, errors.Join(fmt.Errorf("storage: gravar %s: %w", rel, err), tmp.Close())
	}
	if err = tmp.Sync(); err != nil {
		return 0, errors.Join(fmt.Errorf("storage: sincronizar %s: %w", rel, err), tmp.Close())
	}
	if err = tmp.Close(); err != nil {
		return 0, fmt.Errorf("storage: fechar %s: %w", rel, err)
	}
	if err = os.Rename(tmpName, dst); err != nil {
		return 0, fmt.Errorf("storage: renomear para %s: %w", rel, err)
	}
	return written, nil
}

// Open abre rel para leitura. Arquivo inexistente: ErrNotFound.
func (s *Local) Open(rel string) (File, error) {
	p, err := s.Resolve(rel)
	if err != nil {
		return nil, err
	}
	f, err := os.Open(p) //nolint:gosec // p vem de Resolve, que rejeita caminhos fora da raiz (filepath.IsLocal)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, fmt.Errorf("%w: %s", ErrNotFound, rel)
		}
		return nil, fmt.Errorf("storage: abrir %s: %w", rel, err)
	}
	return f, nil
}

// Remove apaga rel. Remover um arquivo que não existe não é erro.
func (s *Local) Remove(rel string) error {
	p, err := s.Resolve(rel)
	if err != nil {
		return err
	}
	if err := os.Remove(p); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("storage: remover %s: %w", rel, err)
	}
	return nil
}
