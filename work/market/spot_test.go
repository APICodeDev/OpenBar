package market

import (
	"testing"
	"time"
)

// The markets OANDA and biquote quote as CFDs and pairs: the metals, the
// index CFDs and the CME's energy keep the CME's hours — their day begins at
// 18:00 in New York, 7 in the morning in Shanghai in winter, where their
// hourly bars break for an hour; Brent and the LME's metals open at 01:00 in
// London; the currency pairs trade round the clock, their day at the midnight
// their feed's daily bars open at.
func TestSpotSession(t *testing.T) {
	for _, c := range []struct {
		id   string
		code string
		ok   bool
		span time.Duration
		fx   bool
		loc  *time.Location
	}{
		{"Oanda:XAUUSD", "XAUUSD", true, 23 * time.Hour, false, nil},
		{"OANDA:XAGUSD", "XAGUSD", true, 23 * time.Hour, false, nil},
		{"Oanda:XPTUSD", "XPTUSD", true, 23 * time.Hour, false, nil},
		{"Biquote:XAUUSD", "XAUUSD", true, 23 * time.Hour, false, nil},
		{"BQ:XPDUSD", "XPDUSD", true, 23 * time.Hour, false, nil},
		{"Biquote:XAUEUR", "XAUEUR", true, 23 * time.Hour, false, nil},
		{"Biquote:XAGJPY", "XAGJPY", true, 23 * time.Hour, false, nil},
		{"Biquote:US30", "US30", true, 23 * time.Hour, false, nil},
		{"Biquote:DE30", "DE30", true, 23 * time.Hour, false, nil},
		{"Biquote:USTEC", "USTEC", true, 23 * time.Hour, false, nil},
		{"Biquote:HK50", "HK50", true, 23 * time.Hour, false, nil},
		{"Biquote:USTEC_X100", "USTEC_X100", true, 23 * time.Hour, false, nil},
		{"Biquote:US30_X10", "US30_X10", true, 23 * time.Hour, false, nil},
		{"Oanda:SPX500USD", "SPX500USD", true, 23 * time.Hour, false, nil},
		{"Oanda:US30USD", "US30USD", true, 23 * time.Hour, false, nil},
		{"Oanda:DE30EUR", "DE30EUR", true, 23 * time.Hour, false, nil},
		{"Oanda:NAS100USD", "NAS100USD", true, 23 * time.Hour, false, nil},
		// The CME's energy: WTI and natural gas on both feeds, copper on
		// OANDA (COMEX), 18:00 to 17:00 in New York.
		{"Biquote:USOIL", "USOIL", true, 23 * time.Hour, false, nil},
		{"Biquote:XNGUSD", "XNGUSD", true, 23 * time.Hour, false, nil},
		{"Oanda:WTICOUSD", "WTICOUSD", true, 23 * time.Hour, false, nil},
		{"Oanda:NATGASUSD", "NATGASUSD", true, 23 * time.Hour, false, nil},
		{"Oanda:XCUUSD", "XCUUSD", true, 23 * time.Hour, false, nil},
		// Brent: 01:00 to 22:00 in London, 20:00 to 17:00 in New York.
		{"Biquote:UKOIL", "UKOIL", true, 21 * time.Hour, false, london},
		{"Oanda:BCOUSD", "BCOUSD", true, 21 * time.Hour, false, london},
		// The LME's metals on biquote: 01:00 to 19:00 in London.
		{"Biquote:XCUUSD", "XCUUSD", true, 18 * time.Hour, false, london},
		{"Biquote:XALUSD", "XALUSD", true, 18 * time.Hour, false, london},
		{"Biquote:XZNUSD", "XZNUSD", true, 18 * time.Hour, false, london},
		{"Biquote:XPBUSD", "XPBUSD", true, 18 * time.Hour, false, london},
		{"Biquote:XNIUSD", "XNIUSD", true, 18 * time.Hour, false, london},
		{"Oanda:EURUSD", "EURUSD", true, 0, true, london},
		{"Oanda:USDJPY", "USDJPY", true, 0, true, london},
		{"Biquote:EURUSD", "EURUSD", true, 0, true, time.UTC},
		{"Biquote:USDCNH", "USDCNH", true, 0, true, time.UTC},
		{"Biquote:DXY", "DXY", true, 0, true, time.UTC},
		// Not CFD feeds' markets OpenBar knows: the synthetic commodity
		// tokens, OANDA's LME metals (it has none) and other feeds.
		{"Biquote:XAUUSDT", "", false, 0, false, nil},
		{"Biquote:CLUSDT", "", false, 0, false, nil},
		{"Biquote:NATGASUSDT", "", false, 0, false, nil},
		{"Oanda:XALUSD", "", false, 0, false, nil},
		{"Oanda:XZNUSD", "", false, 0, false, nil},
		{"Oanda:XPBUSD", "", false, 0, false, nil},
		{"Oanda:XNIUSD", "", false, 0, false, nil},
		{"FX:XAUUSD", "", false, 0, false, nil},
		{"CME:GC", "", false, 0, false, nil},
	} {
		in, ok := SpotSession(c.id)
		if ok != c.ok || in.Code != c.code || in.Spot != c.span || in.FX != c.fx {
			t.Errorf("%s: %+v, %v; want code %q spot %v fx %v", c.id, in, ok, c.code, c.span, c.fx)
			continue
		}
		if c.ok && in.Loc != c.loc {
			t.Errorf("%s: location %v, want %v", c.id, in.Loc, c.loc)
		}
	}
	utc := func(m time.Month, d, h, min int) int64 {
		return time.Date(2026, m, d, h, min, 0, 0, time.UTC).UnixMilli()
	}
	in, _ := SpotSession("Biquote:XAUUSD")
	for _, c := range []struct{ at, want int64 }{
		// 17:00 in New York is 22:00 UTC in winter, 21:00 in summer.
		{utc(12, 17, 22, 0), utc(12, 16, 23, 0)},
		{utc(12, 17, 23, 0), utc(12, 17, 23, 0)},
		{utc(12, 18, 4, 0), utc(12, 17, 23, 0)},
		{utc(7, 2, 21, 0), utc(7, 1, 22, 0)},
		{utc(7, 2, 22, 0), utc(7, 2, 22, 0)},
	} {
		if got := in.SessionStart(c.at); got != c.want {
			t.Errorf("XAUUSD at %s: session from %s, want %s", time.UnixMilli(c.at).UTC(), time.UnixMilli(got).UTC(), time.UnixMilli(c.want).UTC())
		}
	}
	if in.Minutes() != 23*60 {
		t.Errorf("gold's day %d minutes, want 1380", in.Minutes())
	}
	// An index CFD and the CME's energy keep the same hours.
	for _, sym := range []string{"Biquote:US30", "Biquote:USOIL", "Biquote:XNGUSD", "Oanda:WTICOUSD", "Oanda:NATGASUSD", "Oanda:XCUUSD"} {
		s, _ := SpotSession(sym)
		if s.SessionStart(utc(12, 17, 22, 0)) != utc(12, 16, 23, 0) || s.Minutes() != 23*60 {
			t.Errorf("%s: %s, %d minutes", sym, time.UnixMilli(s.SessionStart(utc(12, 17, 22, 0))).UTC(), s.Minutes())
		}
	}
	// Brent opens at 01:00 in London, 20:00 in New York: 21 hours to 22:00
	// in London. The LME's metals open at 01:00 and trade 18 hours to 19:00.
	for _, c := range []struct {
		sym  string
		span time.Duration
	}{
		{"Biquote:UKOIL", 21 * time.Hour},
		{"Oanda:BCOUSD", 21 * time.Hour},
		{"Biquote:XCUUSD", 18 * time.Hour},
		{"Biquote:XALUSD", 18 * time.Hour},
		{"Biquote:XZNUSD", 18 * time.Hour},
		{"Biquote:XPBUSD", 18 * time.Hour},
		{"Biquote:XNIUSD", 18 * time.Hour},
	} {
		s, _ := SpotSession(c.sym)
		if s.Minutes() != int(c.span/time.Minute) {
			t.Errorf("%s: %d minutes, want %d", c.sym, s.Minutes(), int(c.span/time.Minute))
		}
		// Winter: 01:00 in London is 01:00 UTC; before it the day before's.
		if got := s.SessionStart(utc(12, 17, 0, 30)); got != utc(12, 16, 1, 0) {
			t.Errorf("%s at 00:30 UTC: session from %s", c.sym, time.UnixMilli(got).UTC())
		}
		if got := s.SessionStart(utc(12, 17, 1, 0)); got != utc(12, 17, 1, 0) {
			t.Errorf("%s at 01:00 UTC: session from %s", c.sym, time.UnixMilli(got).UTC())
		}
		// Summer: 01:00 in London (BST) is 00:00 UTC.
		if got := s.SessionStart(utc(7, 2, 0, 30)); got != utc(7, 2, 0, 0) {
			t.Errorf("%s at 00:30 UTC in summer: session from %s", c.sym, time.UnixMilli(got).UTC())
		}
	}
	// A pair's day is the whole day, from midnight in London for OANDA's and
	// from midnight UTC for biquote's.
	oandaFx, _ := SpotSession("Oanda:EURUSD")
	if got := oandaFx.SessionStart(utc(12, 17, 23, 30)); got != utc(12, 17, 0, 0) || oandaFx.Minutes() != 1440 {
		t.Errorf("OANDA EURUSD: %s, %d minutes", time.UnixMilli(got).UTC(), oandaFx.Minutes())
	}
	// In summer London's midnight is 23:00 UTC the day before.
	if got := oandaFx.SessionStart(utc(7, 2, 22, 30)); got != utc(7, 1, 23, 0) {
		t.Errorf("OANDA EURUSD in summer: %s", time.UnixMilli(got).UTC())
	}
	bqFx, _ := SpotSession("Biquote:EURUSD")
	if got := bqFx.SessionStart(utc(7, 2, 22, 30)); got != utc(7, 2, 0, 0) || bqFx.Minutes() != 1440 {
		t.Errorf("biquote EURUSD in summer: %s, %d minutes", time.UnixMilli(got).UTC(), bqFx.Minutes())
	}
}

// A spot CFD's day is cut from its hours at its open: 18:00 in New York for
// the CME's markets, 01:00 in London for Brent and the LME's metals.
func TestSpotDayGrouping(t *testing.T) {
	g, ok := spotDay("Biquote:XAUUSD")
	if !ok || g.base != "1h" || g.n != 23 {
		t.Fatalf("spotDay: %+v, %v", g, ok)
	}
	if _, ok := spotDay("Biquote:EURUSD"); ok {
		t.Fatal("a currency pair was cut from hours")
	}
	ny, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Fatal(err)
	}
	var bars []Bar
	for h := time.Date(2026, 12, 14, 18, 0, 0, 0, ny); h.Before(time.Date(2026, 12, 16, 17, 0, 0, 0, ny)); h = h.Add(time.Hour) {
		if h.Hour() == 17 {
			continue // the market's daily break
		}
		bars = append(bars, Bar{T: h.UnixMilli(), O: 1, H: 2, L: 0, C: 1, V: 1})
	}
	got := g.group(bars)
	if len(got) != 2 {
		t.Fatalf("%d days: %+v", len(got), got)
	}
	for i, b := range got {
		want := time.Date(2026, 12, 14+i, 18, 0, 0, 0, ny).UnixMilli()
		if b.T != want || b.V != 23 || b.H != 2 || b.L != 0 {
			t.Errorf("day %d: %+v, want open %s", i, b, time.UnixMilli(want).In(ny))
		}
	}
	// Brent trades 01:00 to 22:00 in London, 21 hourly bars; the LME's copper
	// 01:00 to 19:00, 18.
	for _, c := range []struct {
		sym  string
		n    int
		open time.Duration
	}{
		{"Biquote:UKOIL", 21, time.Hour},
		{"Oanda:BCOUSD", 21, time.Hour},
		{"Biquote:XCUUSD", 18, time.Hour},
		{"Biquote:XALUSD", 18, time.Hour},
	} {
		g, ok := spotDay(c.sym)
		if !ok || g.n != c.n {
			t.Fatalf("%s spotDay: %+v, %v", c.sym, g, ok)
		}
		var bars []Bar
		for d := 14; d <= 16; d++ {
			for k := range c.n {
				bars = append(bars, Bar{T: time.Date(2026, 12, d, 0, 0, 0, 0, time.UTC).Add(c.open + time.Duration(k)*time.Hour).UnixMilli(), O: 1, H: 2, L: 0, C: 1, V: 1})
			}
		}
		got := g.group(bars)
		if len(got) != 3 {
			t.Fatalf("%s: %d days: %+v", c.sym, len(got), got)
		}
		for i, b := range got {
			want := time.Date(2026, 12, 14+i, 0, 0, 0, 0, time.UTC).Add(c.open).UnixMilli()
			if b.T != want || b.V != float64(c.n) || b.H != 2 || b.L != 0 {
				t.Errorf("%s day %d: %+v, want open %s", c.sym, i, b, time.UnixMilli(want).UTC())
			}
		}
	}
}
