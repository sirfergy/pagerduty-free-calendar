package main

import (
	"context"
	"crypto/subtle"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"strconv"
	"sync"
	"time"
)

const maxCalendarBytes = 10 << 20

var (
	errUpstreamUnavailable = errors.New("upstream unavailable")
	errUpstreamTimeout     = errors.New("upstream timeout")
	errUpstreamTooLarge    = errors.New("upstream body is too large")
	errInvalidCalendar     = errors.New("upstream body is not a valid calendar")
)

type upstreamStatusError struct {
	status int
}

func (e *upstreamStatusError) Error() string {
	return "upstream returned a non-success status"
}

type relay struct {
	feedURL *url.URL
	token   string
	client  *http.Client
	now     func() time.Time

	cache calendarCache
}

type calendarCache struct {
	body       []byte
	freshUntil time.Time
	staleUntil time.Time
	lastErr    error
	mu         sync.Mutex
}

func newRelay(feedURL *url.URL, token string, client *http.Client) *relay {
	return &relay{
		feedURL: feedURL,
		token:   token,
		client:  client,
		now:     time.Now,
	}
}

func newUpstreamClient() *http.Client {
	return &http.Client{
		Timeout: upstreamTimeout,
		CheckRedirect: func(_ *http.Request, _ []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}

func (r *relay) handleCalendar(w http.ResponseWriter, request *http.Request) {
	expectedPath := "/calendar/" + r.token + ".ics"
	if len(request.URL.Path) != len(expectedPath) ||
		subtle.ConstantTimeCompare([]byte(request.URL.Path), []byte(expectedPath)) != 1 {
		http.NotFound(w, request)
		return
	}

	body, refreshErr := r.calendar(request.Context())
	if refreshErr != nil {
		log.Printf("calendar refresh failed: %s", safeErrorLabel(refreshErr))
	}
	if body == nil {
		http.Error(w, "calendar temporarily unavailable", http.StatusBadGateway)
		return
	}

	w.Header().Set("Cache-Control", "private, no-store")
	w.Header().Set("Content-Disposition", `inline; filename="calendar.ics"`)
	w.Header().Set("Content-Length", strconv.Itoa(len(body)))
	w.Header().Set("Content-Type", "text/calendar; charset=utf-8")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("X-Robots-Tag", "noindex, nofollow")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(body)
}

func (r *relay) calendar(ctx context.Context) ([]byte, error) {
	r.cache.mu.Lock()
	defer r.cache.mu.Unlock()

	now := r.now()
	if now.Before(r.cache.freshUntil) {
		if len(r.cache.body) > 0 {
			return r.cache.body, nil
		}
		if r.cache.lastErr != nil {
			return nil, r.cache.lastErr
		}
	}

	refreshContext, cancel := context.WithTimeout(context.WithoutCancel(ctx), upstreamTimeout)
	defer cancel()

	body, err := r.fetch(refreshContext)
	now = r.now()
	if err != nil {
		if len(r.cache.body) > 0 && now.Before(r.cache.staleUntil) {
			r.cache.freshUntil = now.Add(refreshBackoff)
			if r.cache.freshUntil.After(r.cache.staleUntil) {
				r.cache.freshUntil = r.cache.staleUntil
			}
			r.cache.lastErr = err
			return r.cache.body, err
		}
		r.cache.body = nil
		r.cache.freshUntil = now.Add(refreshBackoff)
		r.cache.lastErr = err
		return nil, err
	}

	r.cache.body = body
	r.cache.freshUntil = now.Add(cacheTTL)
	r.cache.staleUntil = now.Add(maxStaleAge)
	r.cache.lastErr = nil
	return body, nil
}

func (r *relay) fetch(ctx context.Context) ([]byte, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, r.feedURL.String(), nil)
	if err != nil {
		return nil, errUpstreamUnavailable
	}
	request.Header.Set("Accept", "text/calendar, text/plain;q=0.9")
	request.Header.Set("User-Agent", "pagerduty-free-calendar/1")

	response, err := r.client.Do(request)
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			return nil, errUpstreamTimeout
		}
		return nil, errUpstreamUnavailable
	}
	defer response.Body.Close()

	if response.StatusCode != http.StatusOK {
		return nil, &upstreamStatusError{status: response.StatusCode}
	}
	if response.ContentLength > maxCalendarBytes {
		return nil, errUpstreamTooLarge
	}

	body, err := io.ReadAll(io.LimitReader(response.Body, maxCalendarBytes+1))
	if err != nil {
		return nil, errUpstreamUnavailable
	}
	if len(body) > maxCalendarBytes {
		return nil, errUpstreamTooLarge
	}

	transformed, err := transformCalendar(body)
	if err != nil {
		return nil, errInvalidCalendar
	}
	return transformed, nil
}

func safeErrorLabel(err error) string {
	var statusError *upstreamStatusError
	switch {
	case errors.Is(err, errUpstreamTimeout):
		return "upstream timeout"
	case errors.Is(err, errUpstreamTooLarge):
		return "upstream response too large"
	case errors.Is(err, errInvalidCalendar):
		return "invalid upstream calendar"
	case errors.As(err, &statusError):
		return fmt.Sprintf("upstream status %d", statusError.status)
	default:
		return "upstream unavailable"
	}
}
