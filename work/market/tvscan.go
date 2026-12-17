package market

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
)

// TVScan reads TradingView's screener, scanner.tradingview.com: what its
// stock heatmap draws, a board's largest stocks by market cap with their
// sector, ratios and logo, 500 in one request. No key; reached from
// mainland China without a proxy (measured 2026-12-17: 1.6 to 2.4 s a
// board). It is no published API, so OpenBar falls back to Eastmoney when
// it does not answer.
type TVScan struct {
	HTTP *http.Client
	Base string // the scanner's host, "" for TradingView's; for the tests
}

const tvScanBase = "https://scanner.tradingview.com"

// tvScanMarkets are the scanner's markets for each board.
var tvScanMarkets = map[Board]string{BoardUS: "america", BoardCN: "china", BoardHK: "hongkong", BoardCrypto: "coin"}

var tvStockCols = []string{"name", "description", "logoid", "sector", "close", "change", "market_cap_basic", "Value.Traded", "volume", "float_shares_outstanding", "price_earnings_ttm", "price_book_ratio", "Perf.YTD"}
var tvCoinCols = []string{"base_currency", "base_currency_desc", "base_currency_logoid", "close", "24h_close_change|5", "market_cap_calc", "24h_vol_cmc"}

// Snapshot returns the n largest of b by market cap, largest first. The
// names are as TradingView's Chinese site has them: an A share's Chinese,
// the others' English; the sectors are its English ones, TVSectors in
// Chinese.
func (s TVScan) Snapshot(ctx context.Context, b Board, n int) ([]Stock, error) {
	mkt, ok := tvScanMarkets[b]
	if !ok {
		return nil, fmt.Errorf("tradingview scan: no board %q", b)
	}
	q := map[string]any{"range": []int{0, n}, "options": map[string]string{"lang": "zh"}}
	if b == BoardCrypto {
		q["columns"], q["sort"] = tvCoinCols, map[string]string{"sortBy": "market_cap_calc", "sortOrder": "desc"}
		q["filter"] = []map[string]any{{"left": "market_cap_calc", "operation": "nempty"}}
	} else {
		q["columns"], q["sort"] = tvStockCols, map[string]string{"sortBy": "market_cap_basic", "sortOrder": "desc"}
		q["filter"] = []map[string]any{{"left": "is_primary", "operation": "equal", "right": true}, {"left": "market_cap_basic", "operation": "nempty"}}
		q["symbols"] = map[string]any{"query": map[string]any{"types": []string{"stock", "dr"}}}
	}
	body, _ := json.Marshal(q)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, cmp.Or(s.Base, tvScanBase)+"/"+mkt+"/scan?"+url.Values{"label-product": {"heatmap-stock"}}.Encode(), bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Origin", "https://www.tradingview.com")
	req.Header.Set("User-Agent", "Mozilla/5.0")
	c := cmp.Or(s.HTTP, http.DefaultClient)
	res, err := c.Do(req)
	if err != nil {
		return nil, fmt.Errorf("tradingview scan: %w", err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("tradingview scan: %s", res.Status)
	}
	var r struct {
		Data []struct {
			S string            `json:"s"`
			D []json.RawMessage `json:"d"`
		} `json:"data"`
	}
	if err := json.NewDecoder(res.Body).Decode(&r); err != nil {
		return nil, fmt.Errorf("tradingview scan: %w", err)
	}
	var out []Stock
	for _, row := range r.Data {
		str := func(i int) string {
			var v string
			if i < len(row.D) {
				json.Unmarshal(row.D[i], &v)
			}
			return v
		}
		num := func(i int) float64 {
			if i < len(row.D) {
				return number(row.D[i])
			}
			return 0
		}
		var st Stock
		if b == BoardCrypto {
			base, desc := str(0), str(1)
			if notACoin(base, desc) {
				continue
			}
			st = Stock{ID: base + "USDT", Code: base, Name: cmp.Or(desc, base), Logo: str(2), Last: num(3), Change: num(4), Cap: num(5), Amount: num(6)}
		} else {
			st = Stock{Code: str(0), Name: str(1), Logo: str(2), Sector: str(3), Last: num(4), Change: num(5), Cap: num(6), Amount: num(7), PE: num(10), PB: num(11), YTD: num(12)}
			if float := num(9); float > 0 {
				st.Turnover = num(8) / float * 100
			}
			if st.Sector == "Miscellaneous" {
				st.Sector = ""
			}
			exchange, _, _ := strings.Cut(row.S, ":")
			switch b {
			case BoardUS: // Berkshire's BRK.B is Yahoo's BRK-B
				st.ID = "US:" + strings.ReplaceAll(st.Code, ".", "-")
			case BoardHK: // 700 is Eastmoney's 00700
				st.ID = "HKEX:" + fmt.Sprintf("%05s", st.Code)
			default:
				st.ID = exchange + ":" + st.Code
			}
		}
		if st.Cap > 0 {
			out = append(out, st)
		}
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("tradingview scan: no %s stocks", mkt)
	}
	return out, nil
}

// notACoin is whether TradingView's coin base, described as desc, is
// another thing's price: a stablecoin's, which does not move, a wrapped or
// staked coin's, a tokenized stock's or gold's. TradingView files none of
// them apart (its coin_category is empty, 2026-12-17).
func notACoin(base, desc string) bool {
	if strings.Contains(base, "USD") || base == "DAI" || base == "EURC" {
		return true
	}
	for _, w := range []string{"Wrapped", "Staked", "wst", "Dollar", "Gold", "tokenized", "Restaked"} {
		if strings.Contains(desc, w) {
			return true
		}
	}
	return false
}

// TVLogo is where the logo of a TradingView logoid is: an SVG of a disc's
// square, the mark on its own color.
func TVLogo(id string) string {
	return "https://s3-symbol-logo.tradingview.com/" + id + "--big.svg"
}

// Logo downloads the SVG of a TradingView logoid; ErrNoIcon for an id it
// has none for.
func (s TVScan) Logo(ctx context.Context, id string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, TVLogo(id), nil)
	if err != nil {
		return nil, err
	}
	res, err := cmp.Or(s.HTTP, http.DefaultClient).Do(req)
	if err != nil {
		return nil, fmt.Errorf("logo: %w", err)
	}
	defer res.Body.Close()
	switch {
	case res.StatusCode == http.StatusForbidden || res.StatusCode == http.StatusNotFound:
		return nil, ErrNoIcon
	case res.StatusCode != http.StatusOK:
		return nil, fmt.Errorf("logo: %s", res.Status)
	}
	return io.ReadAll(io.LimitReader(res.Body, maxIcon))
}

// TVSectors are TradingView's sectors in Chinese, as its Chinese site
// names them.
var TVSectors = map[string]string{
	"Electronic Technology": "电子科技", "Technology Services": "科技服务", "Retail Trade": "零售行业", "Communications": "通讯",
	"Consumer Durables": "耐用消费品", "Health Technology": "健康科技", "Finance": "金融", "Energy Minerals": "能源矿产",
	"Consumer Non-Durables": "非耐用消费品", "Health Services": "健康服务", "Producer Manufacturing": "制造业", "Process Industries": "加工制造业",
	"Commercial Services": "商业服务", "Consumer Services": "消费者服务", "Utilities": "公用事业", "Transportation": "运输",
	"Distribution Services": "配送服务", "Non-Energy Minerals": "非能源矿业", "Industrial Services": "工业服务",
}
