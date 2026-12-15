package httpapi

import (
	"context"
	"io"
	"log/slog"
	"net"
	"net/http"
	"testing"
	"time"
)

func TestNewServerTimeouts(t *testing.T) {
	srv := NewServer(":8080", http.NotFoundHandler())
	if srv.ReadHeaderTimeout == 0 || srv.ReadTimeout == 0 || srv.WriteTimeout == 0 || srv.IdleTimeout == 0 {
		t.Errorf("todos os timeouts devem estar definidos: %+v", srv)
	}
}

func TestServeGracefulShutdown(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	started := make(chan struct{})
	release := make(chan struct{})
	h := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		close(started)
		<-release // requisição "lenta" em andamento durante o shutdown
		w.WriteHeader(http.StatusOK)
	})
	srv := NewServer(ln.Addr().String(), h)
	log := slog.New(slog.NewTextHandler(io.Discard, nil))

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- Serve(ctx, srv, ln, log) }()

	respCh := make(chan int, 1)
	go func() {
		resp, err := http.Get("http://" + ln.Addr().String())
		if err != nil {
			respCh <- -1
			return
		}
		respCh <- resp.StatusCode
		if err := resp.Body.Close(); err != nil {
			t.Errorf("fechar corpo: %v", err)
		}
	}()

	<-started
	cancel() // simula o SIGTERM
	time.Sleep(50 * time.Millisecond)
	close(release)

	if code := <-respCh; code != http.StatusOK {
		t.Errorf("requisição em andamento deveria terminar com 200, obtido %d", code)
	}
	select {
	case err := <-done:
		if err != nil {
			t.Errorf("Serve() erro inesperado: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Serve() não retornou após o cancelamento")
	}
}

func TestServeListenerError(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	if err := ln.Close(); err != nil {
		t.Fatal(err)
	}
	srv := NewServer(ln.Addr().String(), http.NotFoundHandler())
	err = Serve(context.Background(), srv, ln, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err == nil {
		t.Error("Serve() com listener fechado deveria falhar")
	}
}
