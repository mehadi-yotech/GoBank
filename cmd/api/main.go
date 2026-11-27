// Command api is the HTTP entrypoint for the Stripe Connect Account service.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"GoBank/internal/modules/stripe_account/application"
	"GoBank/internal/modules/stripe_account/domain"
	mongorepo "GoBank/internal/modules/stripe_account/infrastructure/mongo"
	"GoBank/internal/modules/stripe_account/presentation"
	"GoBank/internal/platform"
	"GoBank/internal/platform/cdn"
	"GoBank/internal/platform/workers"
	"GoBank/internal/shared/auth"
	"GoBank/internal/shared/config"
	"GoBank/internal/shared/crypto"
	"GoBank/internal/shared/logger"
	"GoBank/internal/shared/mongo"
)

const version = "1.0.0"

func main() {
	if err := run(); err != nil {
		fmt.Fprintf(os.Stderr, "fatal: %v\n", err)
		os.Exit(1)
	}
}

func run() error {
	var (
		showVersion  = flag.Bool("version", false, "print version and exit")
		portOverride = flag.Int("port", 0, "override APP_PORT")
	)
	flag.Parse()

	if *showVersion {
		fmt.Println(version)
		return nil
	}

	// SIGINT/SIGTERM are trapped before anything slow is wired, so a Ctrl-C
	// during database startup still exits cleanly.
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	cfg, err := config.Load()
	if err != nil {
		return fmt.Errorf("load config: %w", err)
	}
	if *portOverride != 0 {
		cfg.App.Port = *portOverride
	}
	if err := cfg.CfgValidate(); err != nil {
		return fmt.Errorf("validate config: %w", err)
	}

	log := logger.New(logger.Options{
		Level:   cfg.App.Env,
		JSON:    cfg.App.Env == "production",
		Service: "stripe-account-api",
	})

	mongoClient, err := mongo.NewClient(ctx, cfg.Mongo)
	if err != nil {
		return fmt.Errorf("connect mongo: %w", err)
	}
	// Unlike pool.Close this needs a live context, so bound it explicitly
	// instead of letting a shutdown hang on in-flight Mongo operations.
	defer func() {
		closeCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := mongoClient.Close(closeCtx); err != nil {
			log.Error("mongodb shutdown failed", slog.Any("error", err))
		}
	}()
	log.Info("mongodb client established",
		slog.String("database", cfg.Mongo.Database),
	)

	// Health reports every dependency this process cannot serve without.
	health := func(ctx context.Context) error {
		if err := mongoClient.Ping(ctx); err != nil {
			return fmt.Errorf("mongodb: %w", err)
		}
		return nil
	}

	// --- dependency wiring -------------------------------------------------

	cryptoSvc := crypto.NewAES(cfg.CryptoSecret)

	stripeClient, err := platform.NewStripeClient(platform.StripeClientOptions{
		Config: cfg.Stripe,
		Logger: log,
	})
	if err != nil {
		return fmt.Errorf("build stripe client: %w", err)
	}

	accountRepo := mongorepo.NewAccountRepository(mongoClient, cryptoSvc)
	sessionRepo := mongorepo.NewIdentityVerificationSessionRepository(mongoClient)
	cdnDownloader := cdn.NewDownloader(cfg.CDN)

	docQueue := workers.NewDocumentQueue(100, log)
	docQueue.Start(1)
	defer docQueue.Stop()

	docSvc := application.NewDocumentService(application.DocumentServiceConfig{
		SessionRepo: sessionRepo,
		AccountRepo: accountRepo,
		Stripe:      stripeClient,
		Crypto:      cryptoSvc,
		Downloader:  cdnDownloader,
		Queue:       docQueue,
		APIVersion:  cfg.Stripe.APIVersion,
		Logger:      log,
	})

	accountSvc := application.NewAccountService(application.ServiceConfig{
		AccountRepo: accountRepo,
		Stripe:      stripeClient,
		Crypto:      cryptoSvc,
		Clock:       domain.ClockFunc(time.Now),
		Logger:      log,
	})
	webhookSvc := application.NewWebhookService(accountRepo, stripeClient, docQueue, log, sessionRepo, accountRepo, accountRepo)

	handler := presentation.NewHandler(presentation.HandlerOptions{
		Accounts:      accountSvc,
		Documents:     docSvc,
		Webhooks:      webhookSvc,
		WebhookSecret: cfg.Stripe.WebhookSecret,
		Health:        health,
		Log:           log,
	})

	router := presentation.NewRouter(presentation.RouterOptions{
		Handler: handler,
		Log:     log,
		Auth: auth.Config{
			Secret: cfg.JWTSecret,
			Leeway: 30 * time.Second,
			// AllowScopeBypass stays false: the account-status lookup lives in
			// the User bounded context and is not wired here.
			AllowScopeBypass: false,
		},
	})

	srv := &http.Server{
		Addr:              fmt.Sprintf(":%d", cfg.App.Port),
		Handler:           router,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		// Longer than ReadTimeout because webhook acknowledgement must not be
		// cut off while Stripe waits.
		WriteTimeout: 60 * time.Second,
		IdleTimeout:  120 * time.Second,
	}

	serverErr := make(chan error, 1)
	go func() {
		log.Info("http server starting",
			slog.String("addr", srv.Addr),
			slog.String("env", cfg.App.Env),
			slog.String("version", version),
		)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			serverErr <- err
			return
		}
		serverErr <- nil
	}()

	select {
	case err := <-serverErr:
		return err
	case <-ctx.Done():
		log.Info("shutdown signal received")
	}

	// Give in-flight requests time to finish before forcing the process down.
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	if err := srv.Shutdown(shutdownCtx); err != nil {
		log.Error("graceful shutdown failed", slog.Any("error", err))
		return err
	}
	log.Info("shutdown complete")
	return nil
}
