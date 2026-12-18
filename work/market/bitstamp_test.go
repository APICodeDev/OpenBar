package market

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"
)

// bitstampFake answers /ohlc/ as Bitstamp does: up to limit (at most 1000)
// bars of step every day from listed to newest, the last opening at or
// before end, in seconds.
func bitstampFake(t *testing.T, market string, listed, newest time.Time, asked *[]string) *http.Client {
	return &http.Client{Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
		*asked = append(*asked, r.URL.String())
		if r.URL.Path != "/api/v2/ohlc/"+market+"/" {
			return &http.Response{StatusCode: 404, Status: "404 Not Found", Body: io.NopCloser(strings.NewReader("")), Header: http.Header{}, Request: r}, nil
		}
		q := r.URL.Query()
		step, _ := strconv.ParseInt(q.Get("step"), 10, 64)
		limit, _ := strconv.Atoi(q.Get("limit"))
		end, _ := strconv.ParseInt(q.Get("end"), 10, 64)
		if limit > 1000 {
			t.Errorf("limit %d over 1000", limit)
		}
		var rows []string
		for s := min(end, newest.Unix()) / step * step; s >= listed.Unix() && len(rows) < limit; s -= step {
			rows = append([]string{fmt.Sprintf(`{"timestamp":"%d","open":"1","high":"2","low":"0.5","close":"1.5","volume":"2"}`, s)}, rows...)
		}
		body := `{"data":{"pair":"BTC/USD","ohlc":[` + strings.Join(rows, ",") + `]}}`
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body)), Header: http.Header{}, Request: r}, nil
	})}
}

// Bitstamp's days go back page by page to its first, in August 2011 (#127);
// its weeks, which it has not, are made of them, from Mondays.
func TestBitstampHistory(t *testing.T) {
	ctx := context.Background()
	listed, newest := time.Date(2011, 8, 18, 0, 0, 0, 0, time.UTC), time.Date(2018, 12, 31, 0, 0, 0, 0, time.UTC)
	days := int(newest.Sub(listed).Hours()/24) + 1
	var asked []string
	ex, ok := ExchangeOf("BITSTAMP:BTCUSD")
	if !ok || ex.Name != "Bitstamp" {
		t.Fatalf("BITSTAMP:BTCUSD on %q", ex.Name)
	}
	feed := ex.Feed(bitstampFake(t, "btcusd", listed, newest, &asked), "BITSTAMP:BTCUSD")
	bars, err := feed.Klines(ctx, "BITSTAMP:BTCUSD", "1d", 0, 5000)
	if err != nil {
		t.Fatal(err)
	}
	if len(bars) != days || bars[0].T != listed.UnixMilli() || bars[len(bars)-1].T != newest.UnixMilli() {
		t.Fatalf("%d days from %v to %v, want %d from %v", len(bars), time.UnixMilli(bars[0].T).UTC(), time.UnixMilli(bars[len(bars)-1].T).UTC(), days, listed)
	}
	for i := 1; i < len(bars); i++ {
		if bars[i].T-bars[i-1].T != 86_400_000 {
			t.Fatalf("day %d at %v after %v", i, time.UnixMilli(bars[i].T).UTC(), time.UnixMilli(bars[i-1].T).UTC())
		}
	}
	if len(asked) != 3 {
		t.Fatalf("%d pages for %d days: %v", len(asked), days, asked)
	}

	weeks, err := feed.Klines(ctx, "BITSTAMP:BTCUSD", "1w", newest.UnixMilli(), 3)
	if err != nil {
		t.Fatal(err)
	}
	if len(weeks) != 3 {
		t.Fatalf("%d weeks", len(weeks))
	}
	for _, w := range weeks[:2] {
		if d := time.UnixMilli(w.T).UTC(); d.Weekday() != time.Monday || w.V != 14 {
			t.Fatalf("week %v: %+v, want a Monday's of seven days", d, w)
		}
	}
}

// A perpetual's name asks for its market at Bitstamp; the tickers are split
// between spot pairs and perpetuals, the volume in the quote asset.
func TestBitstampPerpetualsAndTickers(t *testing.T) {
	var asked []string
	listed := time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC)
	ex, _ := ExchangeOf("BITSTAMP:BTCUSD.P")
	feed := ex.Feed(bitstampFake(t, "btcusd-perp", listed, listed.Add(time.Hour), &asked), "BITSTAMP:BTCUSD.P")
	if bars, err := feed.Klines(context.Background(), "BITSTAMP:BTCUSD.P", "1h", 0, 2); err != nil || len(bars) != 2 {
		t.Fatalf("perpetual's bars %v %v, asked %v", bars, err, asked)
	}
	body := []byte(`[{"pair":"BTC/USD","open_24":"40000","last":"44000","volume":"2","market_type":"SPOT"},
		{"pair":"BTC/USD-PERP","open_24":"40000","last":"44000","volume":"3","market_type":"PERPETUAL"}]`)
	for kind, want := range map[string]Ticker{
		"SPOT":      {Symbol: "BITSTAMP:BTCUSD", Open: 40000, Last: 44000, QuoteVolume: 88000},
		"PERPETUAL": {Symbol: "BITSTAMP:BTCUSD.P", Open: 40000, Last: 44000, QuoteVolume: 132000},
	} {
		got, err := parseBitstampTickers(body, kind)
		if err != nil || len(got) != 1 || got[0] != want {
			t.Errorf("%s tickers %+v %v, want %+v", kind, got, err, want)
		}
	}
}
