package market

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"
)

// Binance's spot pairs have bars of a second, of which 15 seconds' are made
// (#113); its perpetuals have none.
func TestBinanceSpotSeconds(t *testing.T) {
	const start = 1_797_000_000_000 // on a minute
	var asked []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		asked = append(asked, q.Get("interval"))
		if q.Get("interval") != "1s" {
			http.Error(w, `{"code":-1120,"msg":"Invalid interval."}`, http.StatusBadRequest)
			return
		}
		limit, _ := strconv.Atoi(q.Get("limit"))
		end := start + 60_000 - 1000
		if e := q.Get("endTime"); e != "" {
			end, _ = strconv.Atoi(e)
			end = end / 1000 * 1000
		}
		var rows []string
		for t := end - (limit-1)*1000; t <= end; t += 1000 {
			p := float64(t-start) / 1000
			rows = append(rows, fmt.Sprintf(`[%d,"%g","%g","%g","%g","1",%d,"1",1,"0.5","0.5","0"]`, t, p, p+0.5, p-0.5, p, t+999))
		}
		fmt.Fprint(w, "["+strings.Join(rows, ",")+"]")
	}))
	defer srv.Close()

	bars, err := Binance{HTTP: srv.Client(), Base: srv.URL}.Klines(context.Background(), "BTCUSDT", "15s", 0, 3)
	if err != nil {
		t.Fatal(err)
	}
	if len(bars) != 3 {
		t.Fatalf("%d bars of 15s, want 3: %+v", len(bars), bars)
	}
	for i, b := range bars {
		open := int64(start + 15_000*(i+1))
		if b.T != open || b.V != 15 || b.O != float64(open-start)/1000 || b.C != b.O+14 {
			t.Fatalf("bar %d: %+v, want opening at %d of 15 seconds' volume", i, b, open)
		}
	}
	for _, iv := range asked {
		if iv != "1s" {
			t.Fatalf("asked Binance for %q bars, want 1s", iv)
		}
	}

	if _, err := (Perp{HTTP: srv.Client(), Base: srv.URL}).Klines(context.Background(), "BTCUSDT", "15s", 0, 3); err == nil {
		t.Fatal("Binance's perpetuals made bars of seconds")
	}
}

// Binance's own 15 seconds' bars, from its history and its stream.
func TestBinanceSecondsLive(t *testing.T) {
	if os.Getenv("CANDLE_LIVE") == "" {
		t.Skip("CANDLE_LIVE=1 asks Binance")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	b := Binance{HTTP: http.DefaultClient}
	bars, err := b.Klines(ctx, "BTCUSDT", "15s", 0, 200)
	if err != nil {
		t.Fatal(err)
	}
	if len(bars) != 200 {
		t.Fatalf("%d bars", len(bars))
	}
	for i := 1; i < len(bars); i++ {
		if bars[i].T-bars[i-1].T != 15_000 || bars[i].T%15_000 != 0 {
			t.Fatalf("bars %d and %d open at %d and %d", i-1, i, bars[i-1].T, bars[i].T)
		}
	}
	got := make(chan Bar, 1)
	go b.Stream(ctx, "BTCUSDT", "15s", func(bar Bar, _ bool, _ int64) {
		select {
		case got <- bar:
		default:
		}
	})
	select {
	case bar := <-got:
		if bar.T%15_000 != 0 || bar.T < bars[len(bars)-1].T {
			t.Fatalf("streamed %+v after %d", bar, bars[len(bars)-1].T)
		}
	case <-ctx.Done():
		t.Fatal("no bar streamed")
	}
}
