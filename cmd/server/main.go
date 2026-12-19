package main

import (
	"context"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"cosmic-post-hub/internal/ai"
	"cosmic-post-hub/internal/config"
	"cosmic-post-hub/internal/crypto"
	"cosmic-post-hub/internal/db"
	"cosmic-post-hub/internal/platforms"
	"cosmic-post-hub/internal/storage"
	"cosmic-post-hub/internal/web"
	"cosmic-post-hub/internal/worker"
)

func main() {
	cfg, err := config.Load()
	if err != nil {
		log.Fatalf("erro ao carregar configuração: %v", err)
	}

	cipher, err := crypto.NewCipher(cfg.TokenEncryptionKey)
	if err != nil {
		log.Fatalf("erro ao iniciar criptografia: %v", err)
	}

	database, err := db.Open(cfg.DatabasePath)
	if err != nil {
		log.Fatalf("erro ao abrir banco SQLite: %v", err)
	}
	defer database.Close()

	var store storage.MediaStore
	switch cfg.StorageDriver {
	case "r2":
		store, err = storage.NewR2Store(
			cfg.R2AccountID,
			cfg.R2AccessKeyID,
			cfg.R2SecretAccessKey,
			cfg.R2Bucket,
			cfg.R2PublicURL,
		)
	default:
		store, err = storage.NewLocalStore(cfg.MediaDir, cfg.BaseURL, cfg.MediaSigningSecret)
	}
	if err != nil {
		log.Fatalf("erro ao iniciar MediaStore (%s): %v", cfg.StorageDriver, err)
	}

	publishers := map[string]platforms.Publisher{
		"instagram": platforms.NewInstagramPublisher(),
		"facebook":  platforms.NewFacebookPublisher(),
		"youtube":   platforms.NewYouTubePublisher(cfg.GoogleClientID, cfg.GoogleClientSecret),
		"tiktok":    platforms.NewTikTokPublisher(),
	}

	scheduler := worker.NewScheduler(
		database,
		store,
		cipher,
		publishers,
		cfg.MediaRetentionHours,
	)

	aiClient := ai.NewGeminiClient(cfg.GeminiAPIKey, cfg.GeminiModel)

	srv, err := web.NewServer(cfg, database, store, cipher, aiClient, scheduler)
	if err != nil {
		log.Fatalf("erro ao iniciar servidor web: %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go scheduler.Start(ctx)

	httpServer := &http.Server{
		Addr:              ":" + cfg.Port,
		Handler:           srv.Routes(),
		ReadHeaderTimeout: 15 * time.Second,
	}

	go func() {
		log.Printf(
			"Cosmic Post Hub rodando em %s (porta %s, storage=%s, db=%s)",
			cfg.BaseURL,
			cfg.Port,
			store.DriverName(),
			cfg.DatabasePath,
		)
		if err := httpServer.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			log.Fatalf("erro no servidor HTTP: %v", err)
		}
	}()

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)
	<-sigCh

	log.Println("Encerrando Cosmic Post Hub com segurança...")
	cancel()
	shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer shutdownCancel()
	_ = httpServer.Shutdown(shutdownCtx)
}
