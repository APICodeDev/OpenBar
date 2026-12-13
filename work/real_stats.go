package main

import (
	"math"
	"sort"
	"strconv"
	"strings"

	"candle/trading"
)

// realClosedTrade is one FIFO-matched entry/exit pair from exchange order history.
// Exchange APIs do not expose a position ticket, so a reduction is paired with
// the oldest still-open fill on the same side (long/short, or net).
type realClosedTrade struct {
	OrderID, Symbol, Side      string
	OpenPrice, ClosePrice, Qty float64
	PnL, ReturnPct             float64
	CloseTime                  int64
}

// realStats is the live account's performance, mirroring paperStats in the
// paper report so both pages show the same cards and equity curve.
type realStats struct {
	Initial, Equity, RealizedPnL, Unrealized float64
	NetPnL, NetPct                           float64
	TotalTrades, Wins, Losses                int
	WinRate, ProfitFactor, MaxDrawdown       float64
	EquityCurve                              []float64
	Closed                                   []realClosedTrade
	PnLByOrder                               map[string]float64
}

type realLot struct{ price, qty float64 }

func realNumber(s string) float64 {
	v, err := strconv.ParseFloat(strings.TrimSpace(s), 64)
	if err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
		return 0
	}
	return v
}

// realFilled covers the filled-state spellings used by the three venues.
// Executed quantity comes first; status is only a fallback.
func realFilled(o trading.Order) bool {
	return realNumber(o.Filled) > 0 || strings.Contains(strings.ToLower(o.Status), "filled")
}

func realFillQty(o trading.Order) float64 {
	if q := realNumber(o.Filled); q > 0 {
		return q
	}
	return realNumber(o.Amount)
}

func realFillPrice(o trading.Order) float64 {
	if p := realNumber(o.AvgPrice); p > 0 {
		return p
	}
	return realNumber(o.Price)
}

// computeRealStats reconstructs closed trades from the current symbol's order
// history and returns the same performance fields the paper report displays.
// balance is the account's quote-currency total; unrealized is the mark-to-
// market PnL of the open position, if any.
func computeRealStats(ex trading.Exchange, orders []trading.Order, balance, unrealized float64) realStats {
	st := realStats{PnLByOrder: map[string]float64{}}
	rows := append([]trading.Order(nil), orders...)
	sort.SliceStable(rows, func(i, j int) bool {
		a, b := trading.OrderTimeValue(rows[i].Time), trading.OrderTimeValue(rows[j].Time)
		if a == 0 {
			a = math.MaxInt64
		}
		if b == 0 {
			b = math.MaxInt64
		}
		return a < b
	})

	// Lots must be paired per symbol. The order panel queries all symbols when
	// its symbol box is empty, so a global pool would match an ETH buy against
	// a BTC sell and report nonsense PnL. Each symbol carries its own FIFO lots.
	type symbolLots struct {
		longs, shorts, nets []realLot
		netPos              float64
	}
	books := map[string]*symbolLots{}
	bookFor := func(sym string) *symbolLots {
		b := books[sym]
		if b == nil {
			b = &symbolLots{}
			books[sym] = b
		}
		return b
	}
	closeLots := func(lots *[]realLot, o trading.Order, qty, price float64, long bool) {
		remaining := qty
		for remaining > 1e-12 && len(*lots) > 0 {
			lot := &(*lots)[0]
			take := math.Min(lot.qty, remaining)
			delta := price - lot.price
			if !long {
				delta = -delta
			}
			pnl := delta * take
			side := "long"
			if !long {
				side = "short"
			}
			st.PnLByOrder[o.ID] += pnl
			st.RealizedPnL += pnl
			st.Closed = append(st.Closed, realClosedTrade{
				OrderID: o.ID, Symbol: o.Symbol, Side: side,
				OpenPrice: lot.price, ClosePrice: price, Qty: take, PnL: pnl,
				ReturnPct: pnl / (lot.price * take) * 100,
				CloseTime: trading.OrderTimeValue(o.Time),
			})
			lot.qty -= take
			remaining -= take
			if lot.qty <= 1e-12 {
				*lots = (*lots)[1:]
			}
		}
	}

	for _, o := range rows {
		if !realFilled(o) {
			continue
		}
		qty, price := realFillQty(o), realFillPrice(o)
		// OKX reports contract counts in sz/accFillSz; convert to base coins
		// with the same face value used when sizing live orders.
		if ex == trading.OKX {
			if face, ok := trading.FaceValue(o.Symbol); ok {
				qty *= face
			}
		}
		if qty <= 0 || price <= 0 {
			continue
		}
		b := bookFor(o.Symbol)
		ps := strings.ToLower(o.PositionSide)
		switch {
		case o.ReduceOnly:
			// A reduce-only fill always closes. When the venue omits
			// positionSide, the side still identifies the closed leg.
			long := o.Side == "sell"
			if ps == "long" {
				long = true
			} else if ps == "short" {
				long = false
			}
			if long {
				closeLots(&b.longs, o, qty, price, true)
			} else {
				closeLots(&b.shorts, o, qty, price, false)
			}
		case ps == "long" || ps == "short":
			long := ps == "long"
			if long == (o.Side == "buy") { // opening: long+buy or short+sell
				if long {
					b.longs = append(b.longs, realLot{price: price, qty: qty})
				} else {
					b.shorts = append(b.shorts, realLot{price: price, qty: qty})
				}
			} else if long {
				closeLots(&b.longs, o, qty, price, true)
			} else {
				closeLots(&b.shorts, o, qty, price, false)
			}
		default:
			// One-way / net account: a buy first covers any short, then opens long.
			if o.Side == "buy" {
				cover := math.Min(qty, math.Max(0, -b.netPos))
				if cover > 0 {
					closeLots(&b.nets, o, cover, price, false)
				}
				if rest := qty - cover; rest > 0 {
					b.nets = append(b.nets, realLot{price: price, qty: rest})
				}
				b.netPos += qty
			} else if o.Side == "sell" {
				cover := math.Min(qty, math.Max(0, b.netPos))
				if cover > 0 {
					closeLots(&b.nets, o, cover, price, true)
				}
				if rest := qty - cover; rest > 0 {
					b.nets = append(b.nets, realLot{price: price, qty: rest})
				}
				b.netPos -= qty
			}
		}
	}

	var won, lost float64
	for _, tr := range st.Closed {
		switch {
		case tr.PnL > 0:
			st.Wins++
			won += tr.PnL
		case tr.PnL < 0:
			st.Losses++
			lost -= tr.PnL
		}
	}
	st.TotalTrades = len(st.Closed)
	if st.TotalTrades > 0 {
		st.WinRate = float64(st.Wins) / float64(st.TotalTrades) * 100
	}
	switch {
	case won <= 0:
	case lost <= 0:
		st.ProfitFactor = won
	default:
		st.ProfitFactor = won / lost
	}

	st.Unrealized = unrealized
	st.Initial = balance - st.RealizedPnL
	st.Equity = balance + unrealized
	st.NetPnL = st.Equity - st.Initial
	if st.Initial > 0 {
		st.NetPct = st.NetPnL / st.Initial * 100
	}
	st.EquityCurve = []float64{st.Initial}
	cumulative := 0.0
	for _, tr := range st.Closed {
		cumulative += tr.PnL
		st.EquityCurve = append(st.EquityCurve, st.Initial+cumulative)
	}
	peak := st.EquityCurve[0]
	for _, v := range st.EquityCurve {
		peak = math.Max(peak, v)
		if peak > 0 {
			st.MaxDrawdown = math.Max(st.MaxDrawdown, (peak-v)/peak*100)
		}
	}
	return st
}
