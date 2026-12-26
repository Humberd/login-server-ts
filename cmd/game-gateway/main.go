package main

import (
	"context"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"github.com/opentibiabr/login-server/src/gateway"
)

func main() {
	log := slog.New(slog.NewTextHandler(os.Stdout, nil))
	config, err := gateway.ConfigFromEnv(os.Getenv)
	if err != nil {
		log.Error("wrong settings", "error", err)
		os.Exit(2)
	}

	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	if err := gateway.New(config, log).Run(ctx); err != nil {
		log.Error("gateway failed", "error", err)
		os.Exit(1)
	}
}
