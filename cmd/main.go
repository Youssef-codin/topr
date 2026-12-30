// Command topr runs as one of three Lambdas, chosen by TOPR_ROLE: api, webhook
// or scheduler. Run outside Lambda it does all three in one process.
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/Youssef-codin/topr/internal/accounts"
	"github.com/Youssef-codin/topr/internal/db"
	"github.com/Youssef-codin/topr/internal/demo"
	"github.com/Youssef-codin/topr/internal/httpapi"
	"github.com/Youssef-codin/topr/internal/ledger"
	"github.com/Youssef-codin/topr/internal/payment/stripe"
	"github.com/Youssef-codin/topr/internal/topups"
	"github.com/Youssef-codin/topr/internal/transfers"
	"github.com/Youssef-codin/topr/internal/utils/env"
	"github.com/aws/aws-lambda-go/lambda"
	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/joho/godotenv"
)

const (
	roleAPI       = "api"
	roleWebhook   = "webhook"
	roleScheduler = "scheduler"
	roleLocal     = "local" // everything; never on Lambda
)

const webhookPath = "/webhook/stripe"

func main() {
	if err := run(context.Background()); err != nil {
		slog.Error("startup failed", "error", err)
		os.Exit(1)
	}
}

func run(ctx context.Context) error {
	onLambda := os.Getenv("AWS_LAMBDA_RUNTIME_API") != ""
	role := roleLocal
	if onLambda {
		slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stdout, nil)))
		role = os.Getenv("TOPR_ROLE")
	} else {
		_ = godotenv.Load(".env.local")
	}

	cfg, err := loadConfig(role, os.Getenv)
	if err != nil {
		return err
	}
	pool, err := pgxpool.New(ctx, cfg.dbURL)
	if err != nil {
		return fmt.Errorf("database config: %w", err)
	}
	defer pool.Close()
	if err := pool.Ping(ctx); err != nil {
		return fmt.Errorf("connect to database: %w", err)
	}
	app := newApp(db.New(pool), cfg)

	switch role {
	case roleAPI:
		lambda.Start(functionURL(app.api()))
	case roleWebhook:
		lambda.Start(functionURL(app.webhook()))
	case roleScheduler:
		lambda.Start(app.runDue)
	default:
		return app.serveLocal(ctx)
	}
	return nil
}

type config struct {
	dbURL  string
	stripe stripe.Config
}

// loadConfig requires only what the role uses, so each Lambda holds only its own
// secrets.
func loadConfig(role string, getenv func(string) string) (config, error) {
	var missing []string
	need := func(name string) string {
		value := getenv(name)
		if value == "" {
			missing = append(missing, name)
		}
		return value
	}

	var cfg config
	if url := getenv("DB_URL"); url != "" {
		cfg.dbURL = url
	} else if url = getenv("GOOSE_DBSTRING"); url != "" {
		cfg.dbURL = url
	} else {
		missing = append(missing, "DB_URL")
	}

	switch role {
	case roleAPI, roleWebhook, roleScheduler, roleLocal:
	default:
		return config{}, fmt.Errorf("TOPR_ROLE must be %s, %s or %s, got %q",
			roleAPI, roleWebhook, roleScheduler, role)
	}
	if role == roleAPI || role == roleLocal {
		cfg.stripe.SecretKey = need("STRIPE_SECRET_KEY")
	}
	if role == roleWebhook || role == roleLocal {
		cfg.stripe.WebhookSecret = need("STRIPE_WEBHOOK_SECRET")
	}

	if len(missing) > 0 {
		return config{}, errors.New("missing environment variables: " + strings.Join(missing, ", "))
	}
	return cfg, nil
}

type app struct {
	cfg       config
	accounts  *accounts.Service
	transfers *transfers.Service
	topups    *topups.Service
	demo      *demo.Service
}

func newApp(database *db.DB, cfg config) *app {
	books := ledger.New(database)
	return &app{
		cfg:       cfg,
		accounts:  accounts.NewService(database),
		transfers: transfers.NewService(database, books),
		topups:    topups.NewService(database, books, stripe.New(cfg.stripe)),
		demo:      demo.NewService(database, books),
	}
}

// api trusts X-User-Id, so only the gateway may be able to reach it.
func (a *app) api() http.Handler {
	return httpapi.New(httpapi.Deps{
		Accounts:  a.accounts,
		Transfers: a.transfers,
		Topups:    a.topups,
		Demo:      a.demo,
	})
}

// webhook is the only thing the public Lambda serves.
func (a *app) webhook() http.Handler {
	r := chi.NewRouter()
	r.Use(middleware.RequestID)
	r.Use(middleware.Recoverer)
	r.Method(http.MethodPost, webhookPath, topups.WebhookHandler(a.topups))
	return r
}

// runDue is one scheduler tick. Its error marks the invocation as failed.
func (a *app) runDue(ctx context.Context) error {
	done, err := a.transfers.RunDue(ctx)
	if err != nil {
		slog.ErrorContext(ctx, "running due transfers", "processed", done, "error", err)
		return err
	}
	if done > 0 {
		slog.InfoContext(ctx, "ran due transfers", "processed", done)
	}
	return nil
}

// serveLocal stands in for all three Lambdas during development.
func (a *app) serveLocal(ctx context.Context) error {
	mux := http.NewServeMux()
	mux.Handle("/", a.api())
	mux.Handle("POST "+webhookPath, a.webhook())

	go func() {
		for range time.Tick(time.Minute) {
			_ = a.runDue(ctx) // already logged
		}
	}()

	srv := localServer(env.GetEnvVar("PORT", "3000"), mux)
	slog.Info("listening", "addr", srv.Addr)
	return srv.ListenAndServe()
}

// localServer listens on loopback only: the API believes any X-User-Id, so
// another machine must not be able to reach it.
func localServer(port string, handler http.Handler) *http.Server {
	return &http.Server{
		Addr:              net.JoinHostPort("127.0.0.1", port),
		Handler:           handler,
		ReadHeaderTimeout: 10 * time.Second,
	}
}
