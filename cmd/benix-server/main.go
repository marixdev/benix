package main

import (
	"context"
	"errors"
	"flag"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/marixdev/benix/internal/web"
)

func main() {
	listen := flag.String("listen", "127.0.0.1:3001", "HTTP listen address")
	db := flag.String("db", "benix-v2.sqlite", "SQLite database path")
	origin := flag.String("origin", "http://127.0.0.1:3001", "public origin of the reports website")
	flag.Parse()
	if err := serve(*listen, *db, *origin); err != nil {
		log.Fatal(err)
	}
}

func serve(listen, path, origin string) error {
	app, err := web.Open(path, origin)
	if err != nil {
		return err
	}
	defer app.Close()
	if err := app.SetFrontend(os.Getenv("BENIX_FRONTEND_DIR")); err != nil {
		return err
	}
	s := &http.Server{Addr: listen, Handler: app.Handler(os.Getenv("BENIX_ADMIN_KEY")), ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 15 * time.Second, WriteTimeout: 15 * time.Second, IdleTimeout: 30 * time.Second}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- s.ListenAndServe() }()
	select {
	case err := <-done:
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return err
	case <-ctx.Done():
		shutdown, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := s.Shutdown(shutdown); err != nil {
			s.Close()
			return err
		}
		return nil
	}
}
