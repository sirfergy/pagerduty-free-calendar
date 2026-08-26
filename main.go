package main

import (
	"context"
	"errors"
	"log"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"regexp"
	"strings"
	"syscall"
	"time"
)

const (
	listenAddress   = ":8080"
	cacheTTL        = 15 * time.Minute
	maxStaleAge     = 24 * time.Hour
	refreshBackoff  = time.Minute
	upstreamTimeout = 15 * time.Second
)

var tokenPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{32,128}$`)

type config struct {
	feedURL *url.URL
	token   string
}

func loadConfig() (config, error) {
	rawFeedURL := os.Getenv("PAGERDUTY_ICS_URL")
	if rawFeedURL == "" {
		return config{}, errors.New("PAGERDUTY_ICS_URL is required")
	}

	feedURL, err := url.ParseRequestURI(rawFeedURL)
	if err != nil || strings.Contains(rawFeedURL, "#") ||
		feedURL.Scheme != "https" || feedURL.Host == "" ||
		feedURL.User != nil {
		return config{}, errors.New("PAGERDUTY_ICS_URL must be a valid HTTPS URL")
	}

	token := os.Getenv("PUBLIC_TOKEN")
	if !tokenPattern.MatchString(token) {
		return config{}, errors.New("PUBLIC_TOKEN must contain 32-128 URL-safe characters")
	}

	return config{feedURL: feedURL, token: token}, nil
}

func main() {
	cfg, err := loadConfig()
	if err != nil {
		log.Fatalf("configuration error: %s", err)
	}

	relay := newRelay(cfg.feedURL, cfg.token, newUpstreamClient())

	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", healthHandler)
	mux.HandleFunc("GET /calendar/", relay.handleCalendar)

	server := &http.Server{
		Addr:              listenAddress,
		Handler:           mux,
		ReadHeaderTimeout: 5 * time.Second,
		WriteTimeout:      20 * time.Second,
		IdleTimeout:       60 * time.Second,
	}

	shutdownContext, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	go func() {
		<-shutdownContext.Done()
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := server.Shutdown(ctx); err != nil {
			log.Printf("graceful shutdown failed")
		}
	}()

	log.Printf("listening on %s", listenAddress)
	if err := server.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		log.Fatalf("server failed")
	}
}

func healthHandler(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte("ok\n"))
}
