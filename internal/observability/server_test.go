package observability

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"
)

func startMetricsServer(t *testing.T) (port int, stop func() error) {
	t.Helper()
	reg := NewRegistry()
	NewWorkerMetrics(reg).Job(JobSuccess)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	errCh := make(chan error, 1)
	go func() {
		errCh <- Serve(ctx, NewMetricsServer(ln.Addr().String(), reg), ln, slog.New(slog.NewTextHandler(io.Discard, nil)), time.Second)
	}()
	return ln.Addr().(*net.TCPAddr).Port, func() error { cancel(); return <-errCh }
}

func get(t *testing.T, url string) (int, string) {
	t.Helper()
	resp, err := http.Get(url)
	if err != nil {
		t.Fatal(err)
	}
	b, err := io.ReadAll(resp.Body)
	if cerr := resp.Body.Close(); cerr != nil {
		t.Errorf("fechar corpo: %v", cerr)
	}
	if err != nil {
		t.Fatal(err)
	}
	return resp.StatusCode, string(b)
}

func TestMetricsServer(t *testing.T) {
	port, stop := startMetricsServer(t)
	base := "http://127.0.0.1:" + strconv.Itoa(port)

	code, body := get(t, base+"/metrics")
	if code != 200 || !strings.Contains(body, `fiapx_worker_jobs_total{result="success"} 1`) || !strings.Contains(body, "go_goroutines") {
		t.Errorf("/metrics = %d:\n%.500s", code, body)
	}
	if code, body := get(t, base+"/healthz"); code != 200 || body != `{"status":"ok"}` {
		t.Errorf("/healthz = %d %q", code, body)
	}
	if code, _ := get(t, base+"/outra"); code != 404 {
		t.Errorf("/outra = %d", code)
	}
	if err := stop(); err != nil {
		t.Errorf("graceful shutdown: %v", err)
	}
	if resp, err := http.Get(base + "/healthz"); err == nil {
		_ = resp.Body.Close()
		t.Error("o servidor deveria estar fechado")
	}
}

func TestServeReturnsListenerError(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	_ = ln.Close()
	err = Serve(context.Background(), NewMetricsServer("", NewRegistry()), ln, slog.New(slog.NewTextHandler(io.Discard, nil)), time.Second)
	if err == nil {
		t.Error("listener fechado deveria dar erro")
	}
}

func TestHealthcheck(t *testing.T) {
	port, stop := startMetricsServer(t)
	defer func() { _ = stop() }()

	var stderr bytes.Buffer
	if code := RunHealthcheck(port, &stderr); code != 0 {
		t.Errorf("saudável: código %d, stderr %q", code, stderr.String())
	}

	// Porta sem ninguém ouvindo.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	closed := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()
	stderr.Reset()
	if code := RunHealthcheck(closed, &stderr); code != 1 || !strings.Contains(stderr.String(), "/healthz") {
		t.Errorf("fora do ar: código %d, stderr %q", code, stderr.String())
	}
}

func TestHealthcheckNon200(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
	}), ReadHeaderTimeout: time.Second}
	go func() { _ = srv.Serve(ln) }()
	defer func() { _ = srv.Close() }()

	var stderr bytes.Buffer
	if code := RunHealthcheck(ln.Addr().(*net.TCPAddr).Port, &stderr); code != 1 || !strings.Contains(stderr.String(), "status 503") {
		t.Errorf("503: código %d, stderr %q", code, stderr.String())
	}
	if err := CheckHealth(context.Background(), http.DefaultClient, "http://[::1"); err == nil {
		t.Error("URL inválida deveria falhar")
	}
}

func TestIsHealthcheck(t *testing.T) {
	for _, tt := range []struct {
		args []string
		want bool
	}{
		{[]string{"api"}, false},
		{[]string{"api", "healthcheck"}, true},
		{[]string{"api", "outro"}, false},
		{nil, false},
	} {
		if got := IsHealthcheck(tt.args); got != tt.want {
			t.Errorf("IsHealthcheck(%v) = %v", tt.args, got)
		}
	}
}

func TestServeMetricsWhile(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()

	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	var duringRun int
	runErr := errors.New("fim do consumer")
	err = ServeMetricsWhile(port, NewRegistry(), log, func() error {
		duringRun = RunHealthcheck(port, io.Discard) // servidor no ar enquanto run executa
		return runErr
	})
	if !errors.Is(err, runErr) {
		t.Errorf("erro = %v, esperado o erro de run", err)
	}
	if duringRun != 0 {
		t.Error("/healthz deveria responder enquanto run executa")
	}
	if RunHealthcheck(port, io.Discard) != 1 {
		t.Error("o servidor deveria fechar depois de run")
	}

	// Porta ocupada: erro antes de chamar run.
	busy, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = busy.Close() }()
	called := false
	err = ServeMetricsWhile(busy.Addr().(*net.TCPAddr).Port, NewRegistry(), log, func() error { called = true; return nil })
	if err == nil || called {
		t.Errorf("porta ocupada: erro = %v, run chamado = %v", err, called)
	}
}
