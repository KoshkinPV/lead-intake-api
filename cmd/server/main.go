package main

import (
	"context"
	"errors"
	"flag"
	"log"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"syscall"
	"time"

	"github.com/KoshkinPV/lead-intake-api/internal/api"
	"github.com/KoshkinPV/lead-intake-api/internal/notify"
	"github.com/KoshkinPV/lead-intake-api/internal/ratelimit"
	"github.com/KoshkinPV/lead-intake-api/internal/store"
	"github.com/KoshkinPV/lead-intake-api/internal/worker"
)

func main() {
	addr := flag.String("addr", envOrDefault("ADDR", ":8080"), "HTTP listen address")
	dataFile := flag.String("data", envOrDefault("DATA_FILE", "data/leads.json"), "path to JSON leads store")
	workers := flag.Int("workers", envIntOrDefault("WORKERS", 4), "number of background notification workers")
	queueSize := flag.Int("queue-size", envIntOrDefault("QUEUE_SIZE", 128), "notification queue capacity")
	rateLimit := flag.Int("rate-limit", envIntOrDefault("RATE_LIMIT_PER_MIN", 30), "max lead requests per minute per IP")
	burst := flag.Int("rate-burst", envIntOrDefault("RATE_LIMIT_BURST", 10), "max burst lead requests per IP")
	flag.Parse()

	st, err := store.NewFileStore(*dataFile)
	if err != nil {
		log.Fatalf("open store: %v", err)
	}

	notifier := notify.NewTelegramClient(
		os.Getenv("TELEGRAM_BOT_TOKEN"),
		os.Getenv("TELEGRAM_CHAT_ID"),
	)

	pool := worker.NewPool(worker.Config{
		Workers:      *workers,
		QueueSize:    *queueSize,
		MaxAttempts:  3,
		RetryBackoff: 500 * time.Millisecond,
	}, notifier, st)

	workerCtx, cancelWorkers := context.WithCancel(context.Background())
	defer cancelWorkers()
	pool.Start(workerCtx)

	limiter := ratelimit.New(*rateLimit, time.Minute, *burst)
	go func() {
		ticker := time.NewTicker(5 * time.Minute)
		defer ticker.Stop()
		for {
			select {
			case <-workerCtx.Done():
				return
			case <-ticker.C:
				limiter.Cleanup(10 * time.Minute)
			}
		}
	}()

	srv := api.NewServer(st, pool, limiter, os.Getenv("ADMIN_TOKEN"))
	httpServer := &http.Server{
		Addr:              *addr,
		Handler:           srv.Handler(),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      15 * time.Second,
		IdleTimeout:       60 * time.Second,
	}

	sigCtx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	go func() {
		log.Printf("lead-intake-api listening on %s (workers=%d, rate=%d/min, data=%s)", *addr, *workers, *rateLimit, *dataFile)
		if err := httpServer.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Fatalf("listen: %v", err)
		}
	}()

	<-sigCtx.Done()
	log.Println("shutting down: stopping HTTP server...")

	httpShutdownCtx, cancelHTTP := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancelHTTP()
	if err := httpServer.Shutdown(httpShutdownCtx); err != nil {
		log.Printf("HTTP shutdown error: %v", err)
	}

	log.Println("shutting down: draining notification worker pool...")
	poolShutdownCtx, cancelPool := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancelPool()
	if err := pool.Shutdown(poolShutdownCtx); err != nil {
		log.Printf("worker pool drain timed out: %v", err)
		cancelWorkers()
	}
	log.Println("shutdown complete")
}

func envOrDefault(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

func envIntOrDefault(key string, fallback int) int {
	v := os.Getenv(key)
	if v == "" {
		return fallback
	}
	n, err := strconv.Atoi(v)
	if err != nil {
		return fallback
	}
	return n
}
