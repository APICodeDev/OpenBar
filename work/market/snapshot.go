package market

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"strconv"
	"strings"
)

// Board is a market Eastmoney lists whole, its stocks by market cap.
type Board string

const (
	BoardUS Board = "us" // NASDAQ, NYSE and AMEX, sectors GICS's
	BoardCN Board = "cn" // Shanghai and Shenzhen A shares, industries Shenwan's
	BoardHK Board = "hk" // Hong Kong's main board and GEM
	// BoardCrypto is the coins by market cap, TradingView's alone: its IDs
	// are Binance's USDT markets.
	BoardCrypto Board = "crypto"
)

// boardFilters are clist's fs for each board.
var boardFilters = map[Board]string{
	BoardUS: "m:105,m:106,m:107",
	BoardCN: "m:1+t:2,m:1+t:23,m:0+t:6,m:0+t:80",
	BoardHK: "m:116+t:3,m:116+t:4",
}

// Stock is one company of a board as the day stands. The ratios Eastmoney
// has none for are 0; Change, Turnover and YTD are percents.
type Stock struct {
	ID, Code, Name string // ID as the chart opens it: "US:BRK-B", "SSE:600519", "HKEX:00700"
	Sector         string // "" when Eastmoney gives none
	Last, Change   float64
	Cap, Amount    float64 // in the board's currency: the market cap, today's turnover
	Turnover       float64 // of the float, today
	PE, PB, YTD    float64 // PE the dynamic one, as Eastmoney's lists show
	Logo           string  // TradingView's logoid, "" for none
}

// Snapshot returns the n largest stocks of b by market cap, largest first,
// in pages of 100, the most clist gives at once.
func (e Eastmoney) Snapshot(ctx context.Context, b Board, n int) ([]Stock, error) {
	fs, ok := boardFilters[b]
	if !ok {
		return nil, fmt.Errorf("eastmoney snapshot: no board %q", b)
	}
	var out []Stock
	for page := 1; len(out) < n; page++ {
		q := url.Values{"pn": {strconv.Itoa(page)}, "pz": {"100"}, "po": {"1"}, "np": {"1"}, "fltt": {"2"}, "invt": {"2"}, "fid": {"f20"},
			"fs": {fs}, "fields": {"f2,f3,f6,f8,f9,f12,f13,f14,f20,f23,f25,f100"}}
		body, err := e.fetch(ctx, e.push(), "/api/qt/clist/get?"+q.Encode())
		if err != nil {
			return nil, fmt.Errorf("eastmoney snapshot: %w", err)
		}
		var r struct {
			Data *struct {
				Total int `json:"total"`
				Diff  []struct {
					Last     json.RawMessage `json:"f2"`
					Change   json.RawMessage `json:"f3"`
					Amount   json.RawMessage `json:"f6"`
					Turnover json.RawMessage `json:"f8"`
					PE       json.RawMessage `json:"f9"`
					Code     string          `json:"f12"`
					Market   int             `json:"f13"`
					Name     string          `json:"f14"`
					Cap      json.RawMessage `json:"f20"`
					PB       json.RawMessage `json:"f23"`
					YTD      json.RawMessage `json:"f25"`
					Sector   string          `json:"f100"`
				} `json:"diff"`
			} `json:"data"`
		}
		if err := json.Unmarshal(body, &r); err != nil {
			return nil, fmt.Errorf("eastmoney snapshot: %w", err)
		}
		if r.Data == nil || len(r.Data.Diff) == 0 {
			break
		}
		for _, d := range r.Data.Diff {
			s := Stock{Code: d.Code, Name: d.Name, Sector: d.Sector, Last: number(d.Last), Change: number(d.Change), Cap: number(d.Cap),
				Amount: number(d.Amount), Turnover: number(d.Turnover), PE: number(d.PE), PB: number(d.PB), YTD: number(d.YTD)}
			switch {
			case b == BoardUS: // BRK_B is Yahoo's BRK-B, written BRK.B
				s.ID, s.Code = "US:"+strings.ReplaceAll(d.Code, "_", "-"), strings.ReplaceAll(d.Code, "_", ".")
			case b == BoardHK:
				s.ID = "HKEX:" + d.Code
			case d.Market == 1:
				s.ID = "SSE:" + d.Code
			default:
				s.ID = "SZSE:" + d.Code
			}
			if s.Sector == "-" {
				s.Sector = ""
			}
			// Unlisted, suspended for good, or Hong Kong's yuan counter of a
			// stock already listed in dollars (腾讯控股-R). In America the
			// ones of no sector are no company: ETNs, corporate units and
			// preferreds, their cap what was issued (36 of the largest 500,
			// 2026-12-17).
			if s.Cap <= 0 || strings.HasSuffix(s.Name, "-R") || b == BoardUS && s.Sector == "" {
				continue
			}
			out = append(out, s)
		}
		if page*100 >= r.Data.Total {
			break
		}
	}
	return out[:min(n, len(out))], nil
}
