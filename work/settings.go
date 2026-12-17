package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
)

// settings are kept between runs in %APPDATA%\OpenBar\settings.json, and on
// macOS in ~/Library/Application Support/OpenBar/settings.json.
type settings struct {
	// Layout is which of TradingView's layouts shows the charts, "" for one
	// chart. Charts are the layout's charts, in TradingView's order, those a
	// layout with fewer hides too; Active is the one the toolbar acts on.
	Layout string `json:",omitempty"`
	Charts []chartSettings
	Active int
	Sync   syncSettings
	// Splits are the shares of the parts of each layout as dragged, by
	// layout and its splits' node: nil for alike.
	Splits map[string][][]float64 `json:",omitempty"`
	// Tabs are the chart area's tabs, each a layout with its charts, and Tab
	// is the one shown: the fields above are that one's. A file from before
	// the tabs has none, and the fields above make the one tab.
	Tabs       []tabSettings `json:",omitempty"`
	Tab        int           `json:",omitzero"`
	Watch      []string
	Chart      style
	Drawings   map[string][]drawing // by market
	DrawColors []hexColor           `json:",omitempty"`
	Magnet     bool
	AutoUpdate bool // check for a new version now and then
	// FuturesRTH shows futures' intraday bars in the regular trading hours
	// only (RTH), not the whole electronic session (ETH).
	FuturesRTH bool `json:",omitempty"`
	// StocksETH shows US stocks' intraday bars with the pre-market and the
	// after-hours (ETH), not the regular hours only (RTH).
	StocksETH bool `json:",omitempty"`
	// Unadjusted shows A shares' and Hong Kong's days, weeks and months as
	// traded (不复权), not adjusted from the newest back (前复权).
	Unadjusted bool `json:",omitempty"`
	// TqUser and TqPass are the 快期 account China's futures come with,
	// kept as they are typed, as the rest of the file.
	TqUser, TqPass string `json:",omitempty"`
	// Sections are the watchlist's sections in the order they show, by key
	// (crypto, futures, us); Folded those folded away.
	Sections []string `json:",omitempty"`
	Folded   []string `json:",omitempty"`
	// Flags are the colored flags on the watchlist's markets, by market:
	// a key of flagColors. WatchDecks are the watchlists of the user's own
	// sections, ActiveDeck the one shown, "" for Watch by market.
	Flags      map[string]string `json:",omitempty"`
	WatchDecks []watchDeck       `json:",omitempty"`
	ActiveDeck string            `json:",omitempty"`
	// SearchKind and SearchExchange are the symbol search's filters, a
	// section's key and an exchange, as last picked: "" for every one.
	SearchKind, SearchExchange string        `json:",omitempty"`
	Screener                   screenerPrefs `json:",omitzero"`
	Market                     mktPrefs      `json:",omitzero"`
	// The choices kept from one run to the next, as last made: the
	// watchlist's sort and flag filter ("" all, "any" or a flag's key),
	// drawings hidden, the text, brush and Fibonacci tools the column shows,
	// the order book open, the notes and the alerts of every market, the
	// replay's speed.
	WatchSort    sortBy  `json:",omitzero"`
	FlagFilter   string  `json:",omitempty"`
	HideDrawings bool    `json:",omitempty"`
	TextTool     string  `json:",omitempty"`
	BrushTool    string  `json:",omitempty"`
	FibTool      string  `json:",omitempty"`
	LineTool     string  `json:",omitempty"`
	ProjTool     string  `json:",omitempty"`
	OrderBook    bool    `json:",omitempty"`
	GEX          bool    `json:",omitempty"` // the options gamma panel open
	NotesAll     bool    `json:",omitempty"`
	AlertsEvery  bool    `json:",omitempty"`
	ReplaySpeed  float64 `json:",omitempty"`
	// WatchCols are the watchlist's columns of numbers as set from its
	// header, nil as they start: see watchcols.go.
	WatchCols []watchColPref `json:",omitempty"`
	// FavTools are the drawing tools on the bar of favorites, which floats
	// over the chart, its top left FavX and FavY of the way across and down
	// it, or with FavTop sits in the top bar; FavBar shows it.
	FavTools   []string
	FavBar     bool
	FavTop     bool
	FavX, FavY float64
	// DrawTools shows the column of drawing tools left of the charts,
	// switched by 画图 beside the market's name; it starts folded away.
	DrawTools bool `json:",omitempty"`

	// StayDrawing keeps a drawing tool in hand once it has drawn, for the
	// next one; LockDrawings keeps every drawing put, each one's own lock
	// kept for when it is off. Both are switched in the column of tools.
	StayDrawing  bool `json:",omitzero"`
	LockDrawings bool `json:",omitzero"`

	// DrawDefaults are how the tools draw, by kind, as kept with 存为默认 in
	// a drawing's settings: its look, not its points.
	DrawDefaults map[string]drawing `json:",omitempty"`

	DrawBarX, DrawBarY float64

	// Templates are indicators kept by name, Workspaces layouts with their
	// charts: see workspace.go.
	Templates  []indTemplate `json:",omitempty"`
	Workspaces []workspace   `json:",omitempty"`
	Workspace  string        `json:",omitempty"` // the one opened or saved last
	// FavIntervals are the bar sizes starred in the menu, the ones the top
	// bar keeps a click away, in its order; CustomIntervals those of the
	// user's own, typed over the chart, which the menu has too.
	FavIntervals []string
	// FavKinds are the indicators starred in their dialog, by key, its 收藏.
	FavKinds        []string `json:",omitempty"`
	CustomIntervals []string `json:",omitempty"`
	// Alerts are the price alerts, of every market: see alerts.go.
	Alerts []priceAlert `json:",omitempty"`
	// Oanda is the user's OANDA account: its token and account, and whether
	// it is the live one. Its markets' bars and prices come with them.
	Oanda oandaSettings `json:",omitempty"`
	// Notes are the per-symbol trade journal notes: see notes.go.
	Notes map[string][]chartNote `json:",omitempty"`
	// LocalAPI enables the loopback-only HTTP JSON bridge (127.0.0.1) for local
	// AI / agent control and snapshots: see agent_api.go. Strictly opt-in.
	LocalAPI     bool `json:",omitempty"`
	LocalAPIPort int  `json:",omitempty"`
	// SyncDir is the folder, as one iCloud Drive, OneDrive or Dropbox
	// syncs, through which this machine shares its setup with others;
	// SyncAt the stamp of the bundle there it last wrote or took: see
	// bundle.go.
	SyncDir string    `json:",omitempty"`
	SyncAt  time.Time `json:",omitzero"`
	// Paper is the live paper trading's: see paper_live.go.
	Paper paperSettings
	// RealBarX and RealBarY keep the real-trading toolbar where it was
	// dragged, as a fraction of the room across and down the chart; the
	// defaults (0.5, 1) dock it bottom-centre. See real_trading_view.go.
	RealBarX, RealBarY float64
	// PaperBarX, PaperBarY and ReplayBarX, ReplayBarY keep the paper
	// trading and the replay bars where they were dragged, as fractions of
	// the room the chart leaves them; (0.5, 1) docks them bottom-centre.
	PaperBarX, PaperBarY   float64
	ReplayBarX, ReplayBarY float64
	// RealTagsHidden hides the chart's live order/PnL pills while keeping
	// their price lines. The zero value keeps them visible for old settings.
	RealTagsHidden bool `json:",omitempty"`
	// RealStopPresets holds the toolbar's entry stop/target levels per venue
	// and symbol, so switching charts never borrows another market's prices.
	RealStopPresets map[string]realStopPreset `json:",omitempty"`

	// RealSizePresets holds the toolbar's order size (mode, fixed amount and
	// percent) per venue and symbol, keeping quantities isolated by market.
	RealSizePresets map[string]realSizePreset `json:",omitempty"`

	// AutoTrade mirrors a strategy chart's signals onto the connected live
	// API account. See strategy_live.go. The webhook is this machine's alone.
	AutoTrade autoTradeSettings `json:",omitempty"`

	// TradeNotify sends a desktop notification and an optional webhook for
	// every live order's result. See strategy_live.go.
	TradeNotify notifySettings `json:",omitempty"`

	// OrderConfirm holds the per-action switches for live trade review
	// dialogs. They are stored as "skip" flags so a settings file written by
	// an older build keeps the old behaviour: every order asks first.
	OrderConfirm orderConfirmSettings `json:",omitempty"`
}

// oandaSettings are what OpenBar needs to ask OANDA: the token and the
// account it belongs to, and whether that account is the live one.
type oandaSettings struct {
	Token   string `json:",omitempty"`
	Account string `json:",omitempty"`
	Live    bool   `json:",omitempty"`
}

// orderConfirmSettings: each true skips that action's confirmation and
// submits at once. The zero value keeps every confirmation on.
type orderConfirmSettings struct {
	SkipAll    bool `json:",omitempty"` // master: skip every action below
	SkipBuy    bool `json:",omitempty"`
	SkipSell   bool `json:",omitempty"`
	SkipClose  bool `json:",omitempty"`
	SkipStop   bool `json:",omitempty"` // set / cancel protection
	SkipCancel bool `json:",omitempty"`
}

// notifySettings is the live order notification config, shared by manual and
// strategy-mirrored orders. The webhook stays on this machine.
type notifySettings struct {
	On      bool   `json:",omitempty"` // desktop notification on each result
	Webhook string `json:",omitempty"` // JSON POST on each result
}

// autoTradeSettings is the strategy → live bridge's persisted configuration.
// On stays off until the user arms it for the session: a saved On must never
// start placing real orders on its own after a restart.
type autoTradeSettings struct {
	IndID      int64   `json:",omitempty"` // the strategy's chart indicator id
	AccountID  string  `json:",omitempty"` // saved API profile used by auto runs; blank follows the toolbar only at arm time
	SizeMode   string  `json:",omitempty"` // "percent" or "fixed"
	SizePct    float64 `json:",omitempty"` // fraction of equity, 0..1
	Amount     string  `json:",omitempty"` // fixed base quantity
	SL, TP     string  `json:",omitempty"` // absolute overrides, blank to use the strategy's
	AllowShort bool    `json:",omitempty"` // mirror short entries too; off unless the user turns it on
	MaxOrders  int     `json:",omitempty"` // per session, 0 for unlimited

	// SignalHook posts a TradingView-style alert when the armed strategy
	// produces a signal on a newly closed bar. The URL and message stay local.
	SignalHook    bool   `json:",omitempty"`
	SignalWebhook string `json:",omitempty"`
	SignalMessage string `json:",omitempty"` // message template, {{placeholders}} filled on send

	// Runs keeps the manager's bindings across a restart. The armed flag,
	// account credentials, per-run parameters and poll cursors are not stored:
	// a restored run is always stopped until the user arms it again.
	Runs []autoRunState `json:",omitempty"`
}

// autoRunState is the durable binding of an autoTradeRuntime. The armed flag,
// credentials, per-run parameters and transient poll state are deliberately
// absent: a restart never re-arms a run, and the user must arm it again with
// the account and settings they want at that time.
type autoRunState struct {
	RunID       string           `json:",omitempty"` // stable binding id for in-flight callbacks
	Key         string           `json:",omitempty"`
	IndID       int64            `json:",omitempty"`
	Symbol      string           `json:",omitempty"`
	Interval    string           `json:",omitempty"`
	Strategy    string           `json:",omitempty"`
	Native      string           `json:",omitempty"`
	Orders      int              `json:",omitempty"`
	LastAt      time.Time        `json:",omitzero"`
	LastMessage string           `json:",omitempty"`
	Primary     bool             `json:",omitempty"`
	AccountID   string           `json:",omitempty"` // selected API account; blank runs migrate to the default account
	Edit        *autoRunSettings `json:",omitempty"` // per-run settings for the next arm; credentials are never stored
}

// chartSettings are a chart's: its market, its bars, its indicators and its comparisons.
type chartSettings struct {
	Symbol     string
	Interval   string
	Indicators []indicator
	Compares   []compareSpec `json:",omitempty"`
	// IndCollapsed folds away the rows of the indicators over the candles;
	// CompareAutoPct is that a comparison switched the scale to percent,
	// which taking the last one off switches back.
	IndCollapsed   bool `json:",omitempty"`
	CompareAutoPct bool `json:",omitempty"`
}

// tabSettings are a tab of the chart area: a layout with its charts, the
// one the toolbar acts on, what they sync and the splits as dragged. It is
// the settings' own fields, one tab's worth: see tabs.go.
type tabSettings struct {
	Layout string `json:",omitempty"`
	Charts []chartSettings
	Active int
	Sync   syncSettings
	Splits [][]float64 `json:",omitempty"`
}

// savedSettings are what the file holds: the settings, and the active
// chart as versions before the layouts kept the one chart.
type savedSettings struct {
	settings
	Symbol     string
	Interval   string
	Indicators []indicator
}

func defaultSettings() settings {
	return settings{
		Charts:       []chartSettings{{Symbol: "BTCUSDT", Interval: "1h"}},
		Sync:         syncSettings{Crosshair: true},
		Watch:        []string{"BTCUSDT", "ETHUSDT", "SOLUSDT", "BNBUSDT", "XRPUSDT", "DOGEUSDT", "SUIUSDT", "ADAUSDT"},
		Chart:        defaultStyle(),
		Magnet:       true,
		AutoUpdate:   true,
		FavTools:     []string{"trend", "hline", "rect", "fib", "long", "short"},
		FavBar:       true,
		FavX:         1,
		FavY:         0.01,
		DrawBarX:     0.5,
		FavIntervals: slices.Clone(defaultFavIntervals),
		Paper:        paperSettings{Acct: newPaperAccount(paperDefaultCapital, 1)},
		RealBarX:     0.5,
		RealBarY:     1,
		PaperBarX:    0.5,
		PaperBarY:    1,
		ReplayBarX:   0.5,
		ReplayBarY:   1,
		AutoTrade: autoTradeSettings{
			SizeMode: "percent", SizePct: 0.5,
			SignalMessage: defaultSignalMessage,
		},
	}
}

func settingsPath() string {
	dir, err := os.UserConfigDir()
	if err != nil {
		return ""
	}
	return filepath.Join(appDir(dir), "settings.json")
}

// appDir is OpenBar's folder in base. OpenBar was Candle up to 0.6.1: the
// first time, Candle's folder becomes OpenBar's, with the settings, the
// drawings, the indicators and the window's place; if it cannot be moved it
// stays in use, so nothing saved is lost.
func appDir(base string) string {
	dir, old := filepath.Join(base, "OpenBar"), filepath.Join(base, "Candle")
	if _, err := os.Stat(dir); err == nil {
		return dir
	}
	if _, err := os.Stat(old); err != nil {
		return dir
	}
	if os.Rename(old, dir) != nil {
		return old
	}
	return dir
}

// loadSettings reads the file; what is missing or damaged keeps its default.
func loadSettings(file string) settings {
	data, _ := os.ReadFile(file)
	return parseSettings(data)
}

// parseSettings are the settings data holds, as a settings file or a
// bundle has them; what is missing or damaged keeps its default. Data from
// before the layouts has the one chart.
func parseSettings(data []byte) settings {
	saved := savedSettings{settings: defaultSettings()}
	saved.Charts = nil
	json.Unmarshal(data, &saved)
	s := saved.settings
	if len(s.Charts) == 0 {
		s.Charts = []chartSettings{{Symbol: saved.Symbol, Interval: saved.Interval, Indicators: saved.Indicators}}
	}
	s.Charts = s.Charts[:min(len(s.Charts), maxCells)]
	for i := range s.Charts {
		s.Charts[i].fix()
	}
	s.Active = min(max(s.Active, 0), len(s.Charts)-1)
	s.Chart.fix()
	for sym, ds := range s.Drawings { // what a damaged file holds that cannot be drawn
		s.Drawings[sym] = slices.DeleteFunc(ds, func(d drawing) bool {
			t, ok := toolOf(d.Kind)
			if t.points <= 0 { // a brush's stroke, a path: two points at least
				return !ok || len(d.Pts) < 2
			}
			return !ok || len(d.Pts) != t.points
		})
	}
	seen := map[string]bool{}
	s.FavTools = slices.DeleteFunc(s.FavTools, func(k string) bool {
		_, ok := starToolOf(k)
		drop := !ok || seen[k]
		seen[k] = true
		return drop
	})
	for _, f := range []*float64{&s.FavX, &s.FavY, &s.DrawBarX, &s.DrawBarY, &s.RealBarX, &s.RealBarY, &s.PaperBarX, &s.PaperBarY, &s.ReplayBarX, &s.ReplayBarY} {
		*f = min(max(*f, 0), 1)
	}
	s.CustomIntervals = slices.DeleteFunc(s.CustomIntervals, func(k string) bool {
		iv, ok := intervalOf(k)
		return !ok || !iv.custom()
	})
	slices.Sort(s.CustomIntervals)
	s.CustomIntervals = slices.Compact(s.CustomIntervals)
	s.FavIntervals = favIntervals(s.FavIntervals, s.CustomIntervals)
	s.Alerts = slices.DeleteFunc(s.Alerts, func(al priceAlert) bool { return !al.valid() })
	for sym, ns := range s.Notes {
		ns = slices.DeleteFunc(ns, func(n chartNote) bool { return !n.valid() })
		if len(ns) == 0 {
			delete(s.Notes, sym)
		} else {
			s.Notes[sym] = ns
		}
	}
	if s.LocalAPIPort != 0 && (s.LocalAPIPort < 1 || s.LocalAPIPort > 65535) {
		s.LocalAPIPort = defaultLocalAPIPort
	}
	if strings.TrimSpace(s.AutoTrade.SignalMessage) == "" {
		s.AutoTrade.SignalMessage = defaultSignalMessage
	}
	s.Paper.Acct.fix()
	fixKept(&s)
	fixTabs(&s)
	return s
}

// favIntervals is keys as the top bar shows them: bar sizes of intervals
// or custom, once each, in the menu's order; none starred, the default
// ones.
func favIntervals(keys, custom []string) []string {
	var out []string
	for _, iv := range intervalsWith(custom) {
		if slices.Contains(keys, iv.key) {
			out = append(out, iv.key)
		}
	}
	if len(out) == 0 {
		return slices.Clone(defaultFavIntervals)
	}
	return out
}

// fix gives a chart missing its market or its bars the default ones.
func (cs *chartSettings) fix() {
	if _, ok := intervalOf(cs.Interval); !ok {
		cs.Interval = "1h"
	}
	if cs.Symbol == "" {
		cs.Symbol = "BTCUSDT"
	}
	cs.Indicators = fixIndicators(cs.Indicators)
	cs.Compares = fixCompares(cs.Compares, cs.Symbol)
}

var settingsJSON = sync.Pool{New: func() any { return new(bytes.Buffer) }}

// saveSettings writes beside the file and renames over it, so a crash halfway
// leaves the old one. An empty name saves nothing, for the tests. On Windows
// an antivirus or a synced folder can hold the file a moment, failing the
// rename: it is tried a few more times, 150ms in all.
func saveSettings(file string, s settings) error {
	if file == "" {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
		return err
	}
	saved := savedSettings{settings: s}
	if len(s.Charts) > 0 {
		cs := s.Charts[min(max(s.Active, 0), len(s.Charts)-1)]
		saved.Symbol, saved.Interval, saved.Indicators = cs.Symbol, cs.Interval, cs.Indicators
	}
	data, err := json.Marshal(saved)
	if err != nil {
		return err
	}
	buf := settingsJSON.Get().(*bytes.Buffer)
	buf.Reset()
	if err = json.Indent(buf, data, "", "  "); err == nil {
		err = writeAtomic(file, buf.Bytes())
	}
	settingsJSON.Put(buf)
	return err
}

// writeAtomic writes data beside file and renames it over file, tried a few
// times as saveSettings says.
func writeAtomic(file string, data []byte) error {
	tmp := file + ".tmp"
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o644)
	if err != nil {
		return err
	}
	_, err = f.Write(data)
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		os.Remove(tmp)
		return err
	}
	for wait := 10 * time.Millisecond; ; wait *= 2 {
		err := os.Rename(tmp, file)
		if err == nil {
			return nil
		}
		if wait > 80*time.Millisecond {
			os.Remove(tmp)
			return err
		}
		time.Sleep(wait)
	}
}
