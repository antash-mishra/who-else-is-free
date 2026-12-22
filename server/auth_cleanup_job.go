package main

import (
	"context"
	"log"
	"time"
)

// startAuthCleanupJob deletes expired sign-in material (refresh keys, email
// codes and admin sessions) once at startup and then every interval until ctx
// ends. It logs counts only.
func startAuthCleanupJob(ctx context.Context, repo *EventRepository, interval time.Duration) {
	purge := func() {
		runCtx, cancel := context.WithTimeout(ctx, time.Minute)
		defer cancel()
		deleted, err := repo.PurgeExpiredRefreshTokens(runCtx, time.Now())
		if err != nil {
			log.Printf("auth cleanup: refresh key purge failed: %v", err)
		} else if deleted > 0 {
			log.Printf("auth cleanup: purged %d refresh key(s)", deleted)
		}
		for _, table := range []loginCodeTable{appLoginCodes, adminLoginCodes} {
			codes, err := repo.PurgeExpiredEmailLoginCodes(runCtx, table, time.Now())
			if err != nil {
				log.Printf("auth cleanup: %s purge failed: %v", table, err)
			} else if codes > 0 {
				log.Printf("auth cleanup: purged %d row(s) from %s", codes, table)
			}
		}
		sessions, err := repo.PurgeExpiredAdminSessions(runCtx, time.Now())
		if err != nil {
			log.Printf("auth cleanup: admin session purge failed: %v", err)
		} else if sessions > 0 {
			log.Printf("auth cleanup: purged %d admin session(s)", sessions)
		}
	}
	go func() {
		purge()
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				purge()
			}
		}
	}()
}
