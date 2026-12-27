// Package main is the Voyage game server, a Go port of comcad/Voyage-Server
// (itself a Cosmic fork). So far it can run the login server; the channel servers
// are a later phase. See docs/PLAN.md.
package main

import (
	"context"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"github.com/dtmirizzi/voyage-go/database"
	"github.com/dtmirizzi/voyage-go/server/login"
)

func main() {
	runLogin := flag.Bool("login", false, "run the login server (port: VOYAGE_LOGIN_PORT, database: VOYAGE_DB)")
	flag.Parse()
	if !*runLogin {
		fmt.Println("voyaged: nothing to run; start the login server with -login (see docs/PLAN.md)")
		return
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := serveLogin(ctx); err != nil {
		slog.Error("voyaged stopped", "err", err)
		os.Exit(1)
	}
}

func serveLogin(ctx context.Context) error {
	cfg, err := login.ConfigFromEnv()
	if err != nil {
		return err
	}
	db, err := database.Open(ctx, database.DSNFromEnv())
	if err != nil {
		return err
	}
	defer func() { _ = db.Close() }()
	srv, err := login.New(cfg, db, slog.Default())
	if err != nil {
		return err
	}
	return srv.ListenAndServe(ctx)
}
