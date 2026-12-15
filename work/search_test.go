package main

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"candle/market"
)

// usList is Nasdaq's list of n made-up stocks and NVIDIA's.
func usList(n int) []byte {
	var b strings.Builder
	b.WriteString("Nasdaq Traded|Symbol|Security Name|Listing Exchange|Market Category|ETF|Round Lot Size|Test Issue|Financial Status|CQS Symbol|NASDAQ Symbol|NextShares\n")
	for i := range n {
		fmt.Fprintf(&b, "Y|Z%c%c%c|Made Up %d Inc. Common Stock|N| |N|100|N||Z|Z|N\n", 'A'+i/676%26, 'A'+i/26%26, 'A'+i%26, i)
	}
	b.WriteString("Y|NVDA|NVIDIA Corporation - Common Stock|Q|Q|N|100|N|N||NVDA|N\n")
	b.WriteString("Y|NVDL|GraniteShares 2x Long NVDA Daily ETF|Q|G|Y|100|N|N||NVDL|N\n")
	return []byte(b.String())
}

// Nasdaq's list is kept in the cache folder a week: fetched once, read from
// there after, fetched again when older, and the old one kept when Nasdaq
// does not answer. Without one, the search still has the popular stocks.
func TestUSListIsKept(t *testing.T) {
	dir := t.TempDir()
	var fetches int
	app := func(fail bool) *application {
		a := testApp()
		a.spawn = func(f func()) { f() }
		a.icons.dir = dir
		a.us.fetch = func(context.Context) ([]byte, error) {
			fetches++
			if fail {
				return nil, errors.New("no answer")
			}
			return usList(1200), nil
		}
		return a
	}
	a := app(false)
	gen := a.searchGen
	a.loadStocks()
	file := filepath.Join(dir, "us-symbols.txt")
	if _, err := os.Stat(file); err != nil || fetches != 1 || len(a.us.list) < 1200 || a.searchGen == gen {
		t.Fatalf("first run: %d fetches, %d stocks, %v", fetches, len(a.us.list), err)
	}
	if hits := a.findings("nvda", 5); len(hits) != 2 || hits[0].Symbol != "US:NVDA" || hits[1].Symbol != "US:NVDL" {
		t.Fatalf("nvda: %v", hits)
	}
	if a.after("US:NVDA") != " 英伟达" || a.after("US:NVDL") != " GraniteShares 2x Long NVDA Daily ETF" {
		t.Fatalf("names: %q %q", a.after("US:NVDA"), a.after("US:NVDL"))
	}
	b := app(true)
	b.loadStocks()
	if fetches != 1 || len(b.us.list) != len(a.us.list) {
		t.Fatalf("kept list: %d fetches, %d stocks", fetches, len(b.us.list))
	}
	old := time.Now().Add(-8 * 24 * time.Hour)
	os.Chtimes(file, old, old)
	c := app(true)
	c.loadStocks()
	if fetches != 2 || len(c.us.list) != len(a.us.list) {
		t.Fatalf("a week old, Nasdaq silent: %d fetches, %d stocks", fetches, len(c.us.list))
	}
	os.Remove(file)
	d := app(true)
	d.loadStocks()
	d.loadStocks() // not again so soon
	if fetches != 3 || d.us.list != nil || d.us.failed.IsZero() {
		t.Fatalf("no list: %d fetches", fetches)
	}
	if hits := d.findings("英伟达", 5); len(hits) != 1 || hits[0].Symbol != "US:NVDA" {
		t.Fatalf("英伟达 without the list: %v", hits)
	}
	if &d.findings("nv", 50)[0] != &d.findings("nv", 50)[0] {
		t.Fatal("searched again for the same query")
	}
}

// The NSE's list is kept as Nasdaq's, and the search finds India's shares
// by code and by name, with the NSE's indices, and names them after.
func TestNSEListSearch(t *testing.T) {
	var b strings.Builder
	b.WriteString("SYMBOL,NAME OF COMPANY, SERIES, DATE OF LISTING, PAID UP VALUE, MARKET LOT, ISIN NUMBER, FACE VALUE\n")
	for i := range 1200 {
		fmt.Fprintf(&b, "Z%c%c%c,Made Up %d Limited,EQ,06-OCT-2008,5,1,INE144J01027,5\n", 'A'+i/676%26, 'A'+i/26%26, 'A'+i%26, i)
	}
	b.WriteString("RELIANCE,Reliance Industries Limited,EQ,29-NOV-1995,10,1,INE002A01018,10\n")
	b.WriteString("M&M,Mahindra & Mahindra Limited,EQ,08-NOV-1995,5,1,INE101A01026,5\n")
	dir := t.TempDir()
	a := testApp()
	a.spawn = func(f func()) { f() }
	a.icons.dir = dir
	a.us.failed = time.Now()
	a.nse.fetch = func(context.Context) ([]byte, error) { return []byte(b.String()), nil }
	a.loadStocks()
	if _, err := os.Stat(filepath.Join(dir, "nse-symbols.csv")); err != nil || len(a.nse.list) != 1202 {
		t.Fatalf("%d shares, %v", len(a.nse.list), err)
	}
	for q, want := range map[string]string{"reliance": "NSE:RELIANCE", "relia": "NSE:RELIANCE", "M&M": "NSE:M&M", "mahindra": "NSE:M&M"} {
		if hits := a.findings(q, 5); len(hits) == 0 || hits[0].Symbol != want {
			t.Errorf("%s: %v", q, hits)
		}
	}
	if hits := a.findings("nifty", 5); !slices.ContainsFunc(hits, func(t market.Ticker) bool { return t.Symbol == "NSE:NIFTY" }) ||
		!slices.ContainsFunc(hits, func(t market.Ticker) bool { return t.Symbol == "NSE:BANKNIFTY" }) {
		t.Errorf("nifty: %v", hits)
	}
	if got := a.after("NSE:RELIANCE"); got != " Reliance Industries Limited" {
		t.Errorf("RELIANCE reads %q", got)
	}
}

// Results show as the query is typed, and Yahoo's search is not asked while
// Nasdaq's list is in.
func TestSearchShowsAtOnce(t *testing.T) {
	prevUS := searchUSDelay
	searchUSDelay = 20 * time.Millisecond
	t.Cleanup(func() { searchUSDelay = prevUS })
	var searches atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "/search") {
			searches.Add(1)
			fmt.Fprint(w, `{"quotes":[]}`)
		}
	}))
	defer srv.Close()
	queue := make(chan func(), 100)
	a := testApp()
	a.yahoo = market.Yahoo{HTTP: srv.Client(), Base: srv.URL}
	a.spawn = func(f func()) { f() }
	a.us.fetch = func(context.Context) ([]byte, error) { return usList(1200), nil }
	a.loadStocks()
	a.spawn = func(f func()) { go f() }
	a.post = func(f func()) { queue <- f }
	tt := newTester(a, true)
	a.openSymSearch("nvd")
	tt.Frame()
	tt.Frame()
	if !symbolRowShown(t, a, tt, "US:NVDA") {
		t.Fatal("NVIDIA is not in the results at once")
	}
	// Long enough for a search of Yahoo's, a moment after the typing, to come.
	for end := time.After(60 * time.Millisecond); ; {
		select {
		case f := <-queue:
			f()
			continue
		case <-end:
		}
		break
	}
	tt.Frame()
	if searches.Load() != 0 {
		t.Fatalf("%d searches of Yahoo's", searches.Load())
	}
	shot(t, tt, "search-nvd")
}
