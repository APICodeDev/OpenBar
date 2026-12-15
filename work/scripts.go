package main

import (
	"cmp"
	"embed"
	"fmt"
	"math"
	"path"
	"strconv"
	"strings"
	"time"

	"candle/market"
	"candle/pine"
)

// The indicators written in Pine Script that OpenBar ships, after
// TradingView's own scripts: run by the same interpreter as the user's.

//go:embed indicators/*.pine
var shipped embed.FS

// shippedScripts are the scripts' files, the sections of the list they go
// in, and more words the search finds them by, in the order they list.
var shippedScripts = []struct{ file, category, alias string }{
	{"wma", "均线", "均线 加权 Weighted"},
	{"hma", "均线", "均线 赫尔 Hull"},
	{"vwma", "均线", "均线 成交量加权"},
	{"vwap", "成交量", "均价 Volume Weighted Average Price"},
	{"kc", "通道", "肯特纳 Keltner Channels"},
	{"donchian", "通道", "唐奇安 Donchian Channels 海龟"},
	{"ichimoku", "趋势", "一目 云图 Ichimoku Cloud"},
	{"sar", "趋势", "抛物线 停损 Parabolic SAR"},
	{"supertrend", "趋势", "超级趋势 SuperTrend"},
	{"dmi", "趋势", "ADX 趋向 Directional Movement Index"},
	{"aroon", "趋势", "阿隆 Aroon"},
	{"pivots", "趋势", "枢轴 高低点 拐点 Pivots High Low HL"},
	{"stochrsi", "震荡", "随机 RSI Stoch RSI"},
	{"cci", "震荡", "顺势 Commodity Channel Index"},
	{"wr", "震荡", "威廉 Williams %R WR"},
	{"roc", "震荡", "变动率 Rate of Change"},
	{"trix", "震荡", "三重 TRIX"},
	{"bias", "震荡", "乖离 BIAS"},
	{"atr", "波动", "真实波幅 Average True Range"},
	{"obv", "成交量", "能量潮 On Balance Volume"},
	{"mfi", "成交量", "资金流量 Money Flow Index"},
	{"cmf", "成交量", "资金流 Chaikin Money Flow"},
	{"strat_ma_cross", "策略", "策略 回测 双均线 交叉 EMA Strategy Backtest"},
	{"strat_supertrend", "策略", "策略 回测 超级趋势 SuperTrend Strategy Backtest"},
	{"strat_trend", "策略", "策略 回测 趋势 跟踪 Trend Following EMA ATR Strategy Backtest"},
	{"smc", "形态", "Smart Money Concepts 聪明钱 市场结构 BOS CHoCH FVG 订单块 Order Block LuxAlgo"},
	{"patterns", "形态", "Candlestick Patterns 蜡烛图 吞没 锤子线 十字星 启明星 黄昏星 TA-Lib"},
	{"chan", "形态", "缠论 Chan Theory 分型 笔 线段 中枢 三买 三卖 买卖点 chanlun"},
	{"linreg", "通道", "Linear Regression Channel 线性回归通道 回归线 R2 Pearson"},
	{"rsi_div", "震荡", "RSI Divergence 背离 底背离 顶背离 隐藏背离"},
}

func init() {
	for _, sh := range shippedScripts {
		src, err := shipped.ReadFile(path.Join("indicators", sh.file+".pine"))
		if err != nil {
			panic(err)
		}
		s, err := pine.CompileLazy(string(src))
		if err != nil {
			panic(fmt.Sprintf("%s.pine: %v", sh.file, err))
		}
		indKinds = append(indKinds, scriptKind(sh.file, s, sh.category, sh.alias))
	}
}

// sourceNames are pine.Sources as the settings name them.
var sourceNames = map[string]string{"close": "收盘价", "open": "开盘价", "high": "最高价", "low": "最低价",
	"hl2": "(高+低)/2", "hlc3": "(高+低+收)/3", "ohlc4": "(开+高+低+收)/4", "hlcc4": "(高+低+收+收)/4", "volume": "成交量"}

func pineSources() []option {
	out := make([]option, len(pine.Sources))
	for i, s := range pine.Sources {
		out[i] = option{strconv.Itoa(i), sourceNames[s]}
	}
	return out
}

// scriptKind is the kind of indicator s works out.
func scriptKind(key string, s *pine.Script, category, alias string) indKind {
	k := indKind{key: key, short: cmp.Or(s.Short, s.Title), name: s.Title, alias: alias, pane: !s.Overlay,
		category: category, script: s, decimals: -1}
	switch {
	case s.Format == "volume":
		k.decimals = -2
	case s.Precision >= 0:
		k.decimals = s.Precision
	case !s.Overlay && s.Format != "price":
		k.decimals = -3 // as many as the values need
	}
	for _, in := range s.Inputs {
		pd := paramDef{name: in.Title, def: in.Def, lo: -1e9, hi: 1e9, step: 1, tip: in.Tooltip, quiet: in.Quiet, group: in.Group, inline: in.Inline}
		if !math.IsNaN(in.Min) {
			pd.lo = in.Min
		}
		if !math.IsNaN(in.Max) {
			pd.hi = in.Max
		}
		switch in.Kind {
		case "float":
			pd.step = 0.1
		case "bool":
			pd.kind = paramBool
		case "source":
			pd.kind, pd.opts = paramChoice, pineSources()
		case "string":
			pd.kind = paramFixed
			if len(in.Options) > 0 {
				pd.kind = paramChoice
				for i, o := range in.Options {
					pd.opts = append(pd.opts, option{strconv.Itoa(i), o})
				}
			}
		case "timeframe":
			pd.kind = paramChoice
			for i, o := range in.Options {
				pd.opts = append(pd.opts, option{strconv.Itoa(i), tfOptionLabel(o)})
			}
		case "color":
			pd.kind = paramColor
		}
		if !math.IsNaN(in.Step) && in.Step > 0 {
			pd.step = in.Step
		}
		if len(in.NumOptions) > 0 {
			pd.kind = paramNumChoice
			for _, o := range in.NumOptions {
				t := strconv.FormatFloat(o, 'f', -1, 64)
				pd.opts = append(pd.opts, option{t, t})
			}
		}
		k.params = append(k.params, pd)
	}
	for _, p := range s.Plots {
		pd := plotDef{name: p.Title, style: plotLine, width: max(p.Width, 1), hidden: p.Hidden, dynamic: p.Dynamic}
		if !p.Dynamic {
			pd.color = packedHex(p.Color)
		}
		k.plots = append(k.plots, pd)
	}
	return k
}

// packedHex is a packed color as #rrggbbaa, "" for none.
func packedHex(c uint32) string {
	if c == 0 {
		return ""
	}
	return fmt.Sprintf("#%08x", c)
}

func packedColor(v float64) (ui8 [4]uint8, ok bool) {
	r, g, b, a, ok := pine.Unpack(v)
	return [4]uint8{r, g, b, a}, ok
}

var chicago, newYork = loadLoc("America/Chicago"), loadLoc("America/New_York")

func loadLoc(name string) *time.Location {
	if l, err := time.LoadLocation(name); err == nil {
		return l
	}
	return time.UTC
}

func (a *application) pineEnv() (pine.Env, string) {
	ms := a.intervalMs()
	n := len(a.bars)
	closed := n > 0 && ms > 0 && time.Now().UnixMilli()+a.clock >= a.bars[n-1].T+ms
	return a.indEnvFor(a.symbol, ms, closed)
}

// indEnvFor is what a script knows of sym's chart, and a key that changes
// with it: the exchange's clock and its trading days, as on TradingView,
// which starts a pair's day at midnight UTC, and the chart's colors.
func (a *application) indEnvFor(sym string, ms int64, closed bool) (pine.Env, string) {
	bg := a.set.Chart.Background.or(a.pal.bg)
	fg := onColor(bg)
	env := pine.Env{Tick: a.tick(sym), Ticker: sym, IntervalMs: ms, Period: tvPeriod(ms), Loc: time.UTC,
		ChartBG: pine.Pack(bg.R, bg.G, bg.B, bg.A), ChartFG: pine.Pack(fg.R, fg.G, fg.B, fg.A),
		DayOf: midnights(time.UTC), LastClosed: closed}
	if in, ok := market.InstrumentOf(sym); ok {
		env.DayOf, env.Loc = in.SessionStart, newYork
		switch {
		case in.Loc != nil:
			env.Loc = in.Loc
		case in.Future:
			env.Loc = chicago
		}
	}
	return env, fmt.Sprint(sym, ms, env.Tick, closed, uint32(env.ChartBG), uint32(env.ChartFG))
}

// tvPeriod is a bar size as TradingView's timeframe.period has it.
func tvPeriod(ms int64) string {
	switch {
	case ms >= 30*86_400_000:
		return "M"
	case ms >= 7*86_400_000:
		return "W"
	case ms >= 86_400_000:
		return "D"
	case ms < 60_000:
		return strconv.FormatInt(ms/1000, 10) + "S"
	}
	return strconv.FormatInt(ms/60_000, 10)
}

// isScriptKey reports whether key is a script of the user's.
func isScriptKey(key string) bool { return strings.HasPrefix(key, "pine:") }

func tfOptionLabel(tf string) string {
	switch tf {
	case "":
		return "图表周期"
	case "D", "W", "M":
		return "1" + tf
	}
	if mins, err := strconv.Atoi(tf); err == nil && mins > 0 {
		if mins%60 == 0 {
			return strconv.Itoa(mins/60) + "h"
		}
		return tf + "m"
	}
	return tf
}
