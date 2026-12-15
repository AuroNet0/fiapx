package processor

import (
	"context"
	"errors"
	"os/exec"
	"strings"
	"testing"
	"time"
)

func requireSh(t *testing.T) {
	t.Helper()
	if _, err := exec.LookPath("sh"); err != nil {
		t.Skip("sh não disponível")
	}
}

func TestExecRunnerCombinesOutputAndReportsExitCode(t *testing.T) {
	requireSh(t)
	out, err := ExecRunner(context.Background(), "sh", "-c", "echo saida; echo erro >&2; exit 3")
	var exitErr *exec.ExitError
	if !errors.As(err, &exitErr) || exitErr.ExitCode() != 3 {
		t.Fatalf("erro = %v, esperado exit status 3", err)
	}
	if !strings.Contains(string(out), "saida") || !strings.Contains(string(out), "erro") {
		t.Errorf("saída combinada = %q", out)
	}
}

func TestExecRunnerRespectsContext(t *testing.T) {
	requireSh(t)
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	start := time.Now()
	if _, err := ExecRunner(ctx, "sh", "-c", "exec sleep 10"); err == nil {
		t.Fatal("comando deveria ser interrompido pelo contexto")
	}
	if time.Since(start) > 2*time.Second {
		t.Errorf("demorou %s para interromper", time.Since(start))
	}
}

// Um processo filho que herda o pipe de saída (sh -> sleep) não prende a
// chamada além de execWaitDelay depois do cancelamento.
func TestExecRunnerDoesNotHangOnInheritedPipes(t *testing.T) {
	requireSh(t)
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	start := time.Now()
	if _, err := ExecRunner(ctx, "sh", "-c", "sleep 30; echo fim"); err == nil {
		t.Fatal("comando deveria ser interrompido pelo contexto")
	}
	if time.Since(start) > execWaitDelay+3*time.Second {
		t.Errorf("demorou %s para interromper", time.Since(start))
	}
}

func TestExecRunnerMissingBinary(t *testing.T) {
	if _, err := ExecRunner(context.Background(), "binario-que-nao-existe-fiapx"); !errors.Is(err, exec.ErrNotFound) {
		t.Errorf("erro = %v, esperado exec.ErrNotFound", err)
	}
}
