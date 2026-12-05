package main

import (
	"context"
	"crypto/subtle"
	"database/sql"
	"fmt"
	"math"
	"net/http"
	"os"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
)

const createTableAPIMetricsHourly = `
CREATE TABLE IF NOT EXISTS api_metrics_hourly (
    hour TEXT NOT NULL,
    method TEXT NOT NULL,
    endpoint TEXT NOT NULL,
    req_count INTEGER NOT NULL DEFAULT 0,
    err_4xx INTEGER NOT NULL DEFAULT 0,
    err_5xx INTEGER NOT NULL DEFAULT 0,
    latency_sum_ms REAL NOT NULL DEFAULT 0,
    max_latency_ms REAL NOT NULL DEFAULT 0,
    PRIMARY KEY (hour, method, endpoint)
);
`

type apiMetricBucketKey struct {
	hour     string
	method   string
	endpoint string
}

type apiMetricBucket struct {
	reqCount     int64
	err4xx       int64
	err5xx       int64
	latencySumMs float64
	maxLatencyMs float64
}

type opsMetricsCollector struct {
	db        *sql.DB
	startedAt time.Time

	mu        sync.Mutex
	pending   map[apiMetricBucketKey]*apiMetricBucket
	latencies []float64
	latCursor int
	latFull   bool
}

const maxLatencySamples = 1024

func newOpsMetricsCollector(db *sql.DB) *opsMetricsCollector {
	if db != nil {
		_, _ = db.Exec(createTableAPIMetricsHourly)
	}
	return &opsMetricsCollector{
		db:        db,
		startedAt: time.Now().UTC(),
		pending:   make(map[apiMetricBucketKey]*apiMetricBucket),
		latencies: make([]float64, 0, maxLatencySamples),
	}
}

func (c *opsMetricsCollector) middleware() gin.HandlerFunc {
	return func(ctx *gin.Context) {
		start := time.Now()
		ctx.Next()

		path := ctx.FullPath()
		if path == "" {
			path = ctx.Request.URL.Path
		}
		// Never record /internal/metrics or /health in API failure metrics.
		if path == "/internal/metrics" || path == "/health" {
			return
		}

		elapsedMs := float64(time.Since(start).Microseconds()) / 1000.0
		status := ctx.Writer.Status()
		hour := time.Now().UTC().Format("2006-01-02T15")
		key := apiMetricBucketKey{
			hour:     hour,
			method:   ctx.Request.Method,
			endpoint: path,
		}

		c.mu.Lock()
		b, ok := c.pending[key]
		if !ok {
			b = &apiMetricBucket{}
			c.pending[key] = b
		}
		b.reqCount++
		if status >= 400 && status < 500 {
			b.err4xx++
		} else if status >= 500 {
			b.err5xx++
		}
		b.latencySumMs += elapsedMs
		if elapsedMs > b.maxLatencyMs {
			b.maxLatencyMs = elapsedMs
		}

		if len(c.latencies) < maxLatencySamples {
			c.latencies = append(c.latencies, elapsedMs)
		} else {
			c.latencies[c.latCursor] = elapsedMs
			c.latCursor = (c.latCursor + 1) % maxLatencySamples
			c.latFull = true
		}
		c.mu.Unlock()
	}
}

func (c *opsMetricsCollector) Flush(ctx context.Context) error {
	if c.db == nil {
		return nil
	}

	c.mu.Lock()
	if len(c.pending) == 0 {
		c.mu.Unlock()
		return nil
	}
	snapshot := c.pending
	c.pending = make(map[apiMetricBucketKey]*apiMetricBucket)
	c.mu.Unlock()

	if _, err := c.db.ExecContext(ctx, createTableAPIMetricsHourly); err != nil {
		return err
	}

	tx, err := c.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	stmt, err := tx.PrepareContext(ctx, `
		INSERT INTO api_metrics_hourly (hour, method, endpoint, req_count, err_4xx, err_5xx, latency_sum_ms, max_latency_ms)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(hour, method, endpoint) DO UPDATE SET
			req_count = req_count + excluded.req_count,
			err_4xx = err_4xx + excluded.err_4xx,
			err_5xx = err_5xx + excluded.err_5xx,
			latency_sum_ms = latency_sum_ms + excluded.latency_sum_ms,
			max_latency_ms = MAX(max_latency_ms, excluded.max_latency_ms);
	`)
	if err != nil {
		return err
	}
	defer stmt.Close()

	for key, b := range snapshot {
		if _, err := stmt.ExecContext(ctx, key.hour, key.method, key.endpoint, b.reqCount, b.err4xx, b.err5xx, b.latencySumMs, b.maxLatencyMs); err != nil {
			return err
		}
	}

	// Prune hourly buckets older than 30 days.
	cutoff := time.Now().UTC().AddDate(0, 0, -30).Format("2006-01-02T15")
	_, _ = tx.ExecContext(ctx, `DELETE FROM api_metrics_hourly WHERE hour < ?;`, cutoff)

	return tx.Commit()
}

func (c *opsMetricsCollector) latencyPercentiles() (float64, float64) {
	c.mu.Lock()
	n := len(c.latencies)
	if n == 0 {
		c.mu.Unlock()
		return 0, 0
	}
	copied := make([]float64, n)
	copy(copied, c.latencies)
	c.mu.Unlock()

	sort.Float64s(copied)
	pick := func(p float64) float64 {
		idx := int(math.Floor(float64(len(copied)-1) * p))
		return math.Round(copied[idx]*10) / 10
	}
	return pick(0.50), pick(0.95)
}

func registerOpsMetricsRoute(r *gin.Engine, repo *EventRepository, ops *opsMetricsCollector) {
	r.GET("/internal/metrics", func(c *gin.Context) {
		expected := strings.TrimSpace(os.Getenv("OPS_METRICS_TOKEN"))
		auth := c.GetHeader("Authorization")
		sent := ""
		if strings.HasPrefix(auth, "Bearer ") {
			sent = strings.TrimSpace(strings.TrimPrefix(auth, "Bearer "))
		}
		if expected == "" || sent == "" || subtle.ConstantTimeCompare([]byte(sent), []byte(expected)) != 1 {
			c.JSON(http.StatusUnauthorized, gin.H{"error": "unauthorized"})
			return
		}

		ctx, cancel := context.WithTimeout(c.Request.Context(), requestTimeout)
		defer cancel()

		_ = ops.Flush(ctx)
		now := time.Now().UTC()
		since24h := now.Add(-24 * time.Hour).Format(time.RFC3339)
		since7d := now.Add(-7 * 24 * time.Hour).Format(time.RFC3339)
		since30d := now.Add(-30 * 24 * time.Hour).Format(time.RFC3339)
		since24hHour := now.Add(-24 * time.Hour).Format("2006-01-02T15")

		activeUsersQuery := `
			SELECT COUNT(DISTINCT uid) FROM (
				SELECT user_id AS uid FROM events WHERE datetime(created_at) >= datetime(?)
				UNION
				SELECT sender_id AS uid FROM messages WHERE datetime(created_at) >= datetime(?)
				UNION
				SELECT user_id AS uid FROM conversation_join_requests WHERE datetime(created_at) >= datetime(?)
				UNION
				SELECT id AS uid FROM users WHERE datetime(created_at) >= datetime(?)
			);
		`
		var dau, wau, mau, newUsers, events24h, joinsApproved24h, messages24h int64
		_ = repo.db.QueryRowContext(ctx, activeUsersQuery, since24h, since24h, since24h, since24h).Scan(&dau)
		_ = repo.db.QueryRowContext(ctx, activeUsersQuery, since7d, since7d, since7d, since7d).Scan(&wau)
		_ = repo.db.QueryRowContext(ctx, activeUsersQuery, since30d, since30d, since30d, since30d).Scan(&mau)
		_ = repo.db.QueryRowContext(ctx, `SELECT COUNT(1) FROM users WHERE datetime(created_at) >= datetime(?);`, since24h).Scan(&newUsers)
		_ = repo.db.QueryRowContext(ctx, `SELECT COUNT(1) FROM events WHERE datetime(created_at) >= datetime(?);`, since24h).Scan(&events24h)
		_ = repo.db.QueryRowContext(ctx, `SELECT COUNT(1) FROM conversation_join_requests WHERE status = 'approved' AND datetime(created_at) >= datetime(?);`, since24h).Scan(&joinsApproved24h)
		_ = repo.db.QueryRowContext(ctx, `SELECT COUNT(1) FROM messages WHERE datetime(created_at) >= datetime(?);`, since24h).Scan(&messages24h)

		var totalReq, err4xx, err5xx int64
		_ = repo.db.QueryRowContext(ctx, `
			SELECT COALESCE(SUM(req_count), 0), COALESCE(SUM(err_4xx), 0), COALESCE(SUM(err_5xx), 0)
			FROM api_metrics_hourly
			WHERE hour >= ?;
		`, since24hHour).Scan(&totalReq, &err4xx, &err5xx)

		var pendingSafety, newHelp, urgentHelp int64
		_ = repo.db.QueryRowContext(ctx, `SELECT COUNT(1) FROM event_reports WHERE status = 'pending';`).Scan(&pendingSafety)
		_ = repo.db.QueryRowContext(ctx, `SELECT COUNT(1) FROM help_submissions WHERE status = 'new';`).Scan(&newHelp)
		_ = repo.db.QueryRowContext(ctx, `SELECT COUNT(1) FROM help_submissions WHERE status = 'new' AND urgent_safety_issue = 1;`).Scan(&urgentHelp)

		p50, p95 := ops.latencyPercentiles()

		issues := make([]gin.H, 0)
		// Counts only — support/safety text and PII never leave the server (see CLAUDE.md).
		if pendingSafety > 0 {
			issues = append(issues, gin.H{
				"id":       fmt.Sprintf("weif-safety-pending-%s", now.Format("2006-01-02")),
				"severity": "high",
				"platform": "backend",
				"title":    fmt.Sprintf("%d pending safety report(s) awaiting review", pendingSafety),
				"summary":  "Open the in-app Admin Support Inbox to review pending safety reports.",
				"count":    pendingSafety,
			})
		}
		if newHelp > 0 {
			sev := "medium"
			if urgentHelp > 0 {
				sev = "high"
			}
			issues = append(issues, gin.H{
				"id":       fmt.Sprintf("weif-help-new-%s", now.Format("2006-01-02")),
				"severity": sev,
				"platform": "backend",
				"title":    fmt.Sprintf("%d new help submission(s) (%d urgent)", newHelp, urgentHelp),
				"summary":  "Open the in-app Admin Support Inbox to review user help tickets.",
				"count":    newHelp,
			})
		}
		if totalReq >= 20 && float64(err5xx)/float64(totalReq) > 0.02 {
			pct := math.Round((float64(err5xx)/float64(totalReq))*10000) / 100
			issues = append(issues, gin.H{
				"id":       fmt.Sprintf("weif-api-5xx-%s", now.Format("2006-01-02")),
				"severity": "critical",
				"platform": "backend",
				"title":    fmt.Sprintf("Backend 5xx error rate elevated (%.2f%%)", pct),
				"summary":  fmt.Sprintf("%d of %d requests returned 5xx in the last 24h.", err5xx, totalReq),
				"count":    err5xx,
			})
		}

		c.JSON(http.StatusOK, gin.H{
			"appId":       "who-else-is-free",
			"generatedAt": now.Format(time.RFC3339),
			"windowHours": 24,
			"health": gin.H{
				"ok":        true,
				"dbOk":      true,
				"uptimeSec": int64(time.Since(ops.startedAt).Seconds()),
			},
			"byPlatform": gin.H{
				"backend": gin.H{
					"dau":             dau,
					"wau":             wau,
					"mau":             mau,
					"newUsers":        newUsers,
					"coreActions":     events24h,
					"coreActionLabel": "events_created",
					"totalRequests":   totalReq,
					"err4xx":          err4xx,
					"err5xx":          err5xx,
					"p50LatencyMs":    p50,
					"p95LatencyMs":    p95,
				},
			},
			"issues": issues,
			"custom": gin.H{
				"joinsApproved24h":    joinsApproved24h,
				"messages24h":         messages24h,
				"pendingSafetyReport": pendingSafety,
				"newHelpSubmissions":  newHelp,
				"urgentHelpCount":     urgentHelp,
			},
		})
	})
}
