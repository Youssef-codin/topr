package main

import (
	"context"
	"log/slog"
	"net/http"
	"os"
	"time"

	"github.com/Youssef-codin/topr/internal/utils/env"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/joho/godotenv"
)

// Temporary entrypoint: only a health check until the rewrite's HTTP handlers
// and Lambda entrypoints exist.
func main() {
	_ = godotenv.Load(".env.local")
	ctx := context.Background()

	pool, err := pgxpool.New(ctx, env.GetEnvVar("GOOSE_DBSTRING", ""))
	if err != nil {
		slog.Error("invalid database config", "error", err)
		os.Exit(1)
	}
	defer pool.Close()
	if err := pool.Ping(ctx); err != nil {
		slog.Error("connection to db failed", "error", err)
		os.Exit(1)
	}

	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthx", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})
	srv := &http.Server{
		Addr:              ":" + env.GetEnvVar("PORT", "3000"),
		Handler:           mux,
		ReadHeaderTimeout: 10 * time.Second,
	}
	if err := srv.ListenAndServe(); err != nil {
		slog.Error("server failed", "error", err)
		os.Exit(1)
	}
}
