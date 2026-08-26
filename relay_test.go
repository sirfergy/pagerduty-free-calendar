package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

const testToken = "0123456789abcdef0123456789abcdef"

func TestHandleCalendar(t *testing.T) {
	var requests atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		requests.Add(1)
		w.Header().Set("Content-Type", "text/calendar")
		_, _ = io.WriteString(w, "BEGIN:VCALENDAR\r\nBEGIN:VEVENT\r\nUID:test\r\nTRANSP:OPAQUE\r\nEND:VEVENT\r\nEND:VCALENDAR\r\n")
	}))
	defer upstream.Close()

	feedURL, err := url.Parse(upstream.URL)
	if err != nil {
		t.Fatal(err)
	}
	relay := newRelay(feedURL, testToken, upstream.Client())

	request := httptest.NewRequest(http.MethodGet, "/calendar/"+testToken+".ics", nil)
	response := httptest.NewRecorder()
	relay.handleCalendar(response, request)

	if response.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200: %s", response.Code, response.Body)
	}
	if got := response.Header().Get("Content-Type"); got != "text/calendar; charset=utf-8" {
		t.Fatalf("Content-Type = %q", got)
	}
	if got := response.Header().Get("Content-Length"); got != strconv.Itoa(response.Body.Len()) {
		t.Fatalf("Content-Length = %q, want %d", got, response.Body.Len())
	}
	if !strings.Contains(response.Body.String(), "TRANSP:TRANSPARENT") ||
		!strings.Contains(response.Body.String(), "X-MICROSOFT-CDO-BUSYSTATUS:FREE") {
		t.Fatalf("response did not force free availability:\n%s", response.Body)
	}

	secondResponse := httptest.NewRecorder()
	relay.handleCalendar(secondResponse, request)
	if got := requests.Load(); got != 1 {
		t.Fatalf("upstream requests = %d, want 1 cached request", got)
	}
}

func TestHandleCalendarHidesUnknownTokens(t *testing.T) {
	feedURL, _ := url.Parse("https://example.invalid/calendar.ics")
	relay := newRelay(feedURL, testToken, &http.Client{})

	request := httptest.NewRequest(http.MethodGet, "/calendar/"+strings.Repeat("f", len(testToken))+".ics", nil)
	response := httptest.NewRecorder()
	relay.handleCalendar(response, request)

	if response.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", response.Code)
	}
}

func TestCalendarServesLastGoodResponseOnRefreshFailure(t *testing.T) {
	initialTime := time.Date(2026, time.August, 25, 12, 0, 0, 0, time.UTC)
	now := initialTime
	var fail atomic.Bool
	var requests atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		requests.Add(1)
		if fail.Load() {
			http.Error(w, "unavailable", http.StatusServiceUnavailable)
			return
		}
		_, _ = io.WriteString(w, "BEGIN:VCALENDAR\r\nBEGIN:VEVENT\r\nUID:cached\r\nEND:VEVENT\r\nEND:VCALENDAR\r\n")
	}))
	defer upstream.Close()

	feedURL, _ := url.Parse(upstream.URL)
	relay := newRelay(feedURL, testToken, upstream.Client())
	relay.now = func() time.Time { return now }

	initial, err := relay.calendar(context.Background())
	if err != nil || len(initial) == 0 {
		t.Fatalf("initial calendar = (%d bytes, err %v)", len(initial), err)
	}

	now = initialTime.Add(maxStaleAge - 30*time.Second)
	fail.Store(true)
	cached, err := relay.calendar(context.Background())
	if err == nil || len(cached) == 0 {
		t.Fatalf("stale calendar = (%d bytes, err %v), want cached body with refresh error", len(cached), err)
	}
	if !bytes.Equal(initial, cached) {
		t.Fatal("stale response differs from last good response")
	}

	cachedDuringBackoff, err := relay.calendar(context.Background())
	if err != nil {
		t.Fatalf("calendar() error during refresh backoff = %v", err)
	}
	if !bytes.Equal(initial, cachedDuringBackoff) {
		t.Fatal("backoff response differs from last good response")
	}
	if got := requests.Load(); got != 2 {
		t.Fatalf("upstream requests = %d, want 2 after refresh backoff", got)
	}

	now = initialTime.Add(maxStaleAge + time.Second)
	expired, err := relay.calendar(context.Background())
	if err == nil || len(expired) != 0 {
		t.Fatalf("expired calendar = (%d bytes, err %v), want no stale body and refresh error", len(expired), err)
	}
	if got := requests.Load(); got != 3 {
		t.Fatalf("upstream requests = %d, want 3 after stale deadline", got)
	}

	_, err = relay.calendar(context.Background())
	if err == nil {
		t.Fatal("calendar() error during cold-cache backoff = nil, want cached refresh error")
	}
	if got := requests.Load(); got != 3 {
		t.Fatalf("upstream requests = %d, want 3 during cold-cache backoff", got)
	}
}

func TestFetchErrorsNeverExposeFeedURL(t *testing.T) {
	const secretMarker = "SUPERSECRET-CALENDAR-TOKEN"
	feedURL, _ := url.Parse("https://example.invalid/private/" + secretMarker + "/feed")
	relay := newRelay(feedURL, testToken, &http.Client{
		Transport: roundTripFunc(func(request *http.Request) (*http.Response, error) {
			return nil, &url.Error{Op: "Get", URL: request.URL.String(), Err: errors.New("network down")}
		}),
	})

	var logs bytes.Buffer
	previousOutput := log.Writer()
	log.SetOutput(&logs)
	t.Cleanup(func() { log.SetOutput(previousOutput) })

	request := httptest.NewRequest(http.MethodGet, "/calendar/"+testToken+".ics", nil)
	response := httptest.NewRecorder()
	relay.handleCalendar(response, request)

	if response.Code != http.StatusBadGateway {
		t.Fatalf("status = %d, want 502", response.Code)
	}
	for source, value := range map[string]string{
		"logs":     logs.String(),
		"response": response.Body.String(),
	} {
		if strings.Contains(value, secretMarker) {
			t.Fatalf("%s exposed the feed secret: %q", source, value)
		}
	}
}

func TestFetchRejectsOversizedAndNonCalendarResponses(t *testing.T) {
	tests := map[string]struct {
		handler http.HandlerFunc
		want    error
	}{
		"oversized": {
			handler: func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Length", "10485761")
				w.WriteHeader(http.StatusOK)
			},
			want: errUpstreamTooLarge,
		},
		"chunked oversized": {
			handler: func(w http.ResponseWriter, _ *http.Request) {
				_, _ = io.Copy(w, strings.NewReader(strings.Repeat("x", maxCalendarBytes+1)))
			},
			want: errUpstreamTooLarge,
		},
		"not calendar": {
			handler: func(w http.ResponseWriter, _ *http.Request) {
				_, _ = io.WriteString(w, "<html>login required</html>")
			},
			want: errInvalidCalendar,
		},
		"truncated calendar": {
			handler: func(w http.ResponseWriter, _ *http.Request) {
				_, _ = io.WriteString(w, "BEGIN:VCALENDAR\r\nBEGIN:VEVENT\r\nUID:truncated\r\n")
			},
			want: errInvalidCalendar,
		},
	}

	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			upstream := httptest.NewServer(test.handler)
			defer upstream.Close()
			feedURL, _ := url.Parse(upstream.URL)
			relay := newRelay(feedURL, testToken, upstream.Client())

			_, err := relay.fetch(context.Background())
			if !errors.Is(err, test.want) {
				t.Fatalf("fetch() error = %v, want %v", err, test.want)
			}
		})
	}
}

func TestCalendarRefreshSurvivesClientCancellation(t *testing.T) {
	started := make(chan struct{})
	release := make(chan struct{})
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		close(started)
		<-release
		_, _ = io.WriteString(w, "BEGIN:VCALENDAR\r\nBEGIN:VEVENT\r\nUID:detached\r\nEND:VEVENT\r\nEND:VCALENDAR\r\n")
	}))
	defer upstream.Close()

	feedURL, _ := url.Parse(upstream.URL)
	relay := newRelay(feedURL, testToken, upstream.Client())
	ctx, cancel := context.WithCancel(context.Background())

	result := make(chan error, 1)
	go func() {
		body, err := relay.calendar(ctx)
		if err == nil && len(body) == 0 {
			err = errors.New("calendar body is empty")
		}
		result <- err
	}()

	<-started
	cancel()
	close(release)
	if err := <-result; err != nil {
		t.Fatalf("calendar() error after caller cancellation = %v", err)
	}
}

func TestUpstreamClientDoesNotFollowRedirects(t *testing.T) {
	var targetRequests atomic.Int32
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		targetRequests.Add(1)
		_, _ = io.WriteString(w, "BEGIN:VCALENDAR\r\nEND:VCALENDAR\r\n")
	}))
	defer target.Close()

	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, request *http.Request) {
		http.Redirect(w, request, target.URL, http.StatusFound)
	}))
	defer upstream.Close()

	feedURL, _ := url.Parse(upstream.URL)
	relay := newRelay(feedURL, testToken, newUpstreamClient())
	_, err := relay.fetch(context.Background())

	var statusError *upstreamStatusError
	if !errors.As(err, &statusError) || statusError.status != http.StatusFound {
		t.Fatalf("fetch() error = %v, want upstream status 302", err)
	}
	if got := targetRequests.Load(); got != 0 {
		t.Fatalf("redirect target requests = %d, want 0", got)
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (fn roundTripFunc) RoundTrip(request *http.Request) (*http.Response, error) {
	return fn(request)
}
