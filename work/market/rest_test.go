package market

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

// A host that throttles this address is left alone, by every request
// after it, for as long as it asks and a minute at least (#82); Bybit's
// throttles in its body and its 403 count; other failures do not.
func TestThrottledHostRests(t *testing.T) {
	sent := map[string]int{}
	answer := map[string]func() *http.Response{
		"a.test": func() *http.Response {
			return &http.Response{StatusCode: 429, Status: "429 Too Many Requests", Header: http.Header{"Retry-After": {"90"}}, Body: io.NopCloser(strings.NewReader("slow down"))}
		},
		"b.test": func() *http.Response {
			return &http.Response{StatusCode: 403, Status: "403 Forbidden", Header: http.Header{}, Body: io.NopCloser(strings.NewReader("access too frequent"))}
		},
		"c.test": func() *http.Response {
			return &http.Response{StatusCode: 404, Status: "404 Not Found", Header: http.Header{}, Body: io.NopCloser(strings.NewReader("no"))}
		},
		"api.bybit.com": func() *http.Response {
			return &http.Response{StatusCode: 200, Status: "200 OK", Header: http.Header{}, Body: io.NopCloser(strings.NewReader(`{"retCode":10006,"retMsg":"Too many visits!","result":{}}`))}
		},
	}
	h := &http.Client{Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
		sent[r.URL.Host]++
		return answer[r.URL.Host](), nil
	})}
	ctx := context.Background()
	for _, c := range []struct {
		host string
		rest time.Duration
	}{{"a.test", 90 * time.Second}, {"b.test", 10 * time.Minute}} {
		for range 3 {
			_, err := get(ctx, h, "https://"+c.host+"/x")
			if !errors.Is(err, ErrThrottled) {
				t.Fatalf("%s: %v, not throttled", c.host, err)
			}
		}
		if d, ok := resting(h, c.host); sent[c.host] != 1 || !ok || d < c.rest-time.Second || d > c.rest {
			t.Fatalf("%s: asked %d times, resting %v for %v, want once and %v", c.host, sent[c.host], ok, d, c.rest)
		}
	}
	for range 2 {
		if _, err := get(ctx, h, "https://c.test/x"); err == nil || errors.Is(err, ErrThrottled) {
			t.Fatalf("a 404: %v", err)
		}
	}
	if _, ok := resting(h, "c.test"); ok || sent["c.test"] != 2 {
		t.Fatalf("a 404 rests the host: asked %d times", sent["c.test"])
	}
	b := Bybit{HTTP: h, Category: "linear"}
	for range 3 {
		if _, err := b.Klines(ctx, "BTCUSDT", "1h", 0, 10); !errors.Is(err, ErrThrottled) {
			t.Fatalf("Bybit 10006: %v, not throttled", err)
		}
	}
	if sent["api.bybit.com"] != 1 {
		t.Fatalf("Bybit asked %d times after its 10006", sent["api.bybit.com"])
	}
	// Another client, as another test's, asks as it likes.
	other := &http.Client{Transport: h.Transport}
	if _, err := get(ctx, other, "https://a.test/x"); sent["a.test"] != 2 || !errors.Is(err, ErrThrottled) {
		t.Fatalf("another client: asked %d times, %v", sent["a.test"], err)
	}
}
