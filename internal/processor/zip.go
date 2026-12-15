package processor

import (
	"archive/zip"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
)

// CreateZip cria em zipPath um arquivo ZIP contendo files (apenas o nome base
// de cada um, com compressão Deflate). Todos os erros são verificados,
// inclusive no fechamento do ZIP; em caso de falha o arquivo parcial é removido.
func CreateZip(files []string, zipPath string) (err error) {
	if len(files) == 0 {
		return errors.New("criar ZIP: nenhum arquivo informado")
	}

	out, err := os.Create(zipPath) //nolint:gosec // caminho gerado pelo próprio sistema (storage.Resolve / diretório temporário do job)
	if err != nil {
		return fmt.Errorf("criar ZIP: %w", err)
	}
	defer func() {
		if err != nil {
			err = errors.Join(err, removeIfExists(zipPath))
		}
	}()

	zw := zip.NewWriter(out)
	for _, f := range files {
		if err = addFileToZip(zw, f); err != nil {
			return errors.Join(err, zw.Close(), out.Close())
		}
	}

	if err = zw.Close(); err != nil {
		return errors.Join(fmt.Errorf("finalizar ZIP: %w", err), out.Close())
	}
	if err = out.Close(); err != nil {
		return fmt.Errorf("fechar ZIP: %w", err)
	}
	return nil
}

func addFileToZip(zw *zip.Writer, path string) (err error) {
	f, err := os.Open(path) //nolint:gosec // frames gerados pelo ffmpeg no diretório temporário do job
	if err != nil {
		return fmt.Errorf("abrir %s: %w", filepath.Base(path), err)
	}
	defer func() {
		if cerr := f.Close(); cerr != nil {
			err = errors.Join(err, fmt.Errorf("fechar %s: %w", filepath.Base(path), cerr))
		}
	}()

	info, err := f.Stat()
	if err != nil {
		return fmt.Errorf("ler informações de %s: %w", filepath.Base(path), err)
	}

	header, err := zip.FileInfoHeader(info)
	if err != nil {
		return fmt.Errorf("cabeçalho ZIP de %s: %w", filepath.Base(path), err)
	}
	header.Name = filepath.Base(path)
	header.Method = zip.Deflate

	w, err := zw.CreateHeader(header)
	if err != nil {
		return fmt.Errorf("adicionar %s ao ZIP: %w", header.Name, err)
	}
	if _, err := io.Copy(w, f); err != nil {
		return fmt.Errorf("copiar %s para o ZIP: %w", header.Name, err)
	}
	return nil
}

func removeIfExists(path string) error {
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("remover ZIP parcial: %w", err)
	}
	return nil
}
