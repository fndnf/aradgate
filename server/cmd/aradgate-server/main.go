package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"github.com/aradgate/aradgate/internal/api"
	"github.com/aradgate/aradgate/internal/audit"
	"github.com/aradgate/aradgate/internal/config"
	"github.com/aradgate/aradgate/internal/store/sqlite"
)

const usage = `Usage: aradgate-server [command]

Commands:
  serve                           run the server (default)
  reset-totp --username <admin>   replace a lost authenticator and end all sessions
  version                         print the version
`

func main() {
	command, args := "serve", []string{}
	if len(os.Args) > 1 {
		command, args = os.Args[1], os.Args[2:]
	}
	var err error
	switch command {
	case "serve":
		err = serve(config.LoadFromEnv())
	case "reset-totp":
		err = resetTOTP(config.LoadFromEnv(), args)
	case "version":
		fmt.Println("aradgate-server", api.Version)
	case "help", "-h", "--help":
		fmt.Print(usage)
	default:
		fmt.Fprintf(os.Stderr, "unknown command %q\n\n%s", command, usage)
		os.Exit(2)
	}
	if err != nil {
		log.Fatal(err)
	}
}

func serve(cfg config.Config) error {
	handler, err := api.NewServer(cfg)
	if err != nil {
		return err
	}
	defer handler.Close()

	srv := &http.Server{
		Addr:              cfg.ListenAddr,
		Handler:           handler,
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       2 * time.Minute,
	}
	srv.RegisterOnShutdown(handler.StopStreams)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	failed := make(chan error, 1)
	go func() { failed <- srv.ListenAndServe() }()
	log.Printf("AradGate server %s listening on %s", api.Version, cfg.ListenAddr)
	select {
	case err := <-failed:
		return err
	case <-ctx.Done():
	}
	stop()
	log.Print("shutting down")
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if err := srv.Shutdown(ctx); err != nil && !errors.Is(err, context.DeadlineExceeded) {
		return err
	}
	return nil
}

func resetTOTP(cfg config.Config, args []string) error {
	fs := flag.NewFlagSet("reset-totp", flag.ExitOnError)
	username := fs.String("username", "", "administrator to reset (required)")
	_ = fs.Parse(args)
	if *username == "" {
		fs.Usage()
		os.Exit(2)
	}
	path := filepath.Join(cfg.DataDir, api.DatabaseFile)
	if _, err := os.Stat(path); err != nil {
		return fmt.Errorf("no AradGate database (check ARADGATE_DATA_DIR): %w", err)
	}
	store, err := sqlite.Open(path)
	if err != nil {
		return err
	}
	defer store.Close()
	service, err := api.OpenAuth(cfg, store, time.Now)
	if err != nil {
		return err
	}
	ctx := context.Background()
	secret, uri, err := service.ResetTOTP(ctx, *username)
	if err != nil {
		return err
	}
	if err := audit.New(store).Log(ctx, audit.Entry{ActorType: "system", ActorName: "aradgate-server", Module: "auth", Action: "totp.reset", Target: *username}); err != nil {
		log.Printf("audit: %v", err)
	}
	fmt.Printf("TOTP secret of %q was replaced and all sessions were ended.\n\nSecret: %s\nURI:    %s\n\nAdd it to your authenticator app, then clear this terminal.\n", *username, secret, uri)
	return nil
}
