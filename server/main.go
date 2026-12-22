package main

import (
	"context"
	"log"
	"net/http"
	"os"
	"time"
)

// Use /data for Fly.io volume mount, fallback to local for development
func getDatabasePath() string {
	if _, err := os.Stat("/data"); err == nil {
		return "/data/event.sqlite"
	}
	return "event.sqlite"
}

var databasePath = getDatabasePath()

func main() {
	if len(os.Args) > 1 {
		loadServerEnv()
		os.Exit(runServerCommand(os.Args[1:], databasePath, os.Stdout, os.Stderr))
	}

	database, err := openDB(databasePath)
	if err != nil {
		log.Fatalf("failed to open database: %v", err)
	}
	defer func() {
		if err := database.Close(); err != nil {
			log.Printf("error closing database: %v", err)
		}
	}()

	// Load optional server/.env so local dev can configure secrets easily.
	loadServerEnv()

	if flushSentry := initSentry(); flushSentry != nil {
		defer flushSentry()
	}

	repo := NewEventRepository(database)

	signer, err := newTokenSignerFromEnv()
	if err != nil {
		log.Fatalf("failed to load session signer: %v", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	if err := repo.Init(ctx); err != nil {
		log.Fatalf("failed to run migrations: %v", err)
	}

	if err := repo.EnsureSeedData(ctx); err != nil {
		log.Printf("failed to seed database: %v", err)
	}

	bootstrapEmails := parseAdminBootstrapEmails(os.Getenv("ADMIN_BOOTSTRAP_EMAILS"))
	if len(bootstrapEmails) > 0 {
		granted, err := repo.BootstrapAdmins(ctx, bootstrapEmails)
		if err != nil {
			log.Printf("failed to bootstrap admin users: %v", err)
		} else if granted > 0 {
			log.Printf("bootstrapped %d admin user(s)", granted)
		}
	}

	pushSender := InitPushSender(ctx, repo)
	chatHub := NewChatHub(repo, signer, pushSender)

	eventHandler := NewEventHandler(repo, chatHub)
	authHandler := NewAuthHandler(repo, signer)
	backfillCtx, cancelBackfill := context.WithTimeout(context.Background(), 30*time.Second)
	if hashed, err := repo.BackfillIdentityHashes(backfillCtx, authHandler.identityHasher); err != nil {
		log.Printf("failed to backfill identity hashes: %v", err)
	} else if hashed > 0 {
		log.Printf("backfilled %d identity hash(es)", hashed)
	}
	cancelBackfill()
	profileHandler := NewProfileHandler(repo, chatHub)
	pushHandler := NewPushHandler(repo, pushSender)
	startReportRetentionJob(context.Background(), repo, 24*time.Hour)
	startAuthCleanupJob(context.Background(), repo, 24*time.Hour)
	go chatHub.Run()
	public := setupRouter(eventHandler, authHandler, profileHandler, chatHub, pushHandler, signer)
	admin := setupAdminRouter(NewAdminSessionHandler(authHandler), chatHub)

	port := os.Getenv("PORT")
	if port == "" {
		port = "8080"
	}
	if err := http.ListenAndServe(":"+port, hostDispatcher(public, admin)); err != nil {
		log.Fatalf("failed to start server: %v", err)
	}
}
