package main

import (
	"cmp"
	"context"
	"errors"
	"maps"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo/ui"

	"candle/lang"
	"candle/market"
)

// The stream's state, for the toolbar.
const (
	connecting = iota
	live
	reconnecting
)

// What the pointer drags.
const (
	dragNone = iota
	dragChart
	dragAxis     // the price axis
	dragCreate   // a drawing being drawn
	dragDrawing  // a drawing, or one of its points
	dragSep      // the line above an indicator's pane
	dragPaneAxis // an indicator's pane's price axis
	dragMeasure  // the measure being stretched
)

// application is the window's state. Everything here belongs to the main
// thread: background work hands its results over with post.
type application struct {
	chartContext *ui.Context
	bin          market.Binance
	yahoo        market.Yahoo     // CME futures and US stocks
	tv           market.TVScan    // the market map's boards and logos
	east         market.Eastmoney // the search by Chinese names
	oanda        market.Oanda     // OANDA's account: forex, metals and CFDs
	bq           market.Biquote   // biquote.io: forex, metals and CFDs, and coins
	tq           *market.TqSdk    // China's futures, with a 快期 account
	postModel    func(func())     // dispatch on the main thread without requesting a window frame
	post         func(func())     // runs fn on the main thread
	spawn        func(func())     // starts background work; the tests drop it
	file         string
	set          settings
	// saveErr is why the settings last failed to save, "" once they do;
	// while it is not, the chart says so and saving is tried again.
	saveErr   string
	saveRetry bool

	// The layout's charts, cells holding them all, those it hides too (as
	// TradingView keeps them, for a layout with more), and the one the
	// toolbar acts on. cell is the one being built, drawn or handled.
	*cell
	cells       []*cell
	active      int
	maxed       int                      // the chart maximized, -1 for none
	feeds       map[string]*sharedFeed   // by feedKey
	compareFeed func(string) market.Feed // optional feed override for compare tests
	cross       crossPoint               // where the crosshair is, this frame
	splitHeld   string                   // the line between charts being dragged
	layoutMenu  bool                     // the layout menu is open
	tabMenu     bool                     // the menu a new tab starts from is open
	tabMiddle   int                      // 1 + the tab the middle button went down on, 0 for none
	tabsSub     bool                     // the layout menu shows the ways a new tab starts
	pendTab     *tabSettings             // the tab the search makes once it picks a market
	watchMenu   bool                     // the menu of where the watchlist goes is open
	ivMenu      bool                     // the menu of every bar size is open
	typeMenu    bool                     // the menu of chart types is open
	zoneMenu    bool                     // the bottom bar's menu of time zones is open
	shotMenu    bool                     // the snapshot's menu is open
	toolsMenu   bool                     // the tools popover menu is open
	pal         palette                  // the colors the last frame drew with, for a snapshot
	ivq         ivQuick                  // the box a digit typed opens, to switch the bar size
	ivNew       ivNew                    // the bar size being made at the foot of the menu of them
	naming      naming                   // a list's or a section's name being typed
	reveal      string                   // the market the watchlist scrolls to, stepped to by the keys
	// The symbol search over the charts: open, shown last frame, and whether
	// it is adding a comparison overlay instead of switching the main symbol.
	symSearch, symShown, symSearchCompare bool
	exMenu                                bool    // the symbol search's menu of exchanges is open
	winW                                  float32 // the window's width in the content's DIPs, as the last frame had it
	bar                                   barFit  // how much the top bar folds to fit
	watchBand                             ui.Rect // the watchlist's band under the charts, as the last frame had it
	area                                  ui.Rect // the charts' area in the window, as the last frame had it
	clock                                 int64   // Binance's clock minus this machine's, ms

	// The watchlist and the search.
	infos     map[string]market.Symbol
	quotes    map[string]market.Ticker
	all       []market.Ticker
	allState  int             // 0 not asked, 1 loading, 2 loaded, 3 failed
	perps     []market.Ticker // every perpetual, for the search
	perpState int             // as allState
	others    []market.Ticker // the other exchanges' markets, for the search
	query     string          // what is typed in the search box
	qb        searchBox       // the box's caret, selection and composition
	stopWatch context.CancelFunc
	icons     icons                          // the coins' icons
	usFound   map[string][]market.Instrument // Yahoo's answers for US stocks, by query, until usList is in
	usNames   map[string]string              // the stocks' names, from those answers
	usAsking  string                         // the query being asked
	zhFound   map[string][]market.Instrument // what Eastmoney's search found for queries in Chinese, by query
	zhNames   map[string]string              // the US stocks' Chinese names, from those answers
	zhAsking  string                         // the query being asked
	us        stockDir                       // the US stocks and ETFs, from Nasdaq's list
	nse       stockDir                       // India's NSE shares, from the NSE's list
	// oandaList are the markets the OANDA account has, read with its token;
	// oandaKinds is the section of the search each is filed under.
	oandaList    []market.Instrument
	oandaByID    map[string]int
	oandaKinds   map[string]string
	oandaLoading bool
	oandaGen     int // grows when the account changes; a load from before it is dropped
	oandaFailed  time.Time
	oandaFetch   func(context.Context) ([]byte, error)
	bqList       []market.Instrument // biquote's markets, quoted in the last week
	bqByID       map[string]int      // where in bqList each ID is
	bqKinds      map[string]string   // each of them's section in the search: bq_forex…
	bqLoading    bool
	bqFailed     time.Time // when the list last did not come
	bqFetch      func(context.Context) ([]byte, error)
	// The search's instrument lists, cached on disk so it works before they
	// come. The fetchers are fields so it can be tested without a network.
	allFetch, perpFetch, othersFetch func(context.Context) ([]market.Ticker, error)
	searchGen                        int // grows as what the search looks through changes
	watchRevision                    *ui.Signal[int]
	popupSignals                     map[*bool]*ui.Signal[bool]
	uiReaders                        map[any]func()
	foldSignal                       *ui.Signal[int]
	legendLayout                     *ui.Signal[int]
	found                            foundCache
	dayOpens                         map[string]dayOpen  // Binance's markets' prices as the day began, by symbol
	ext                              map[string]extState // US stocks' pre-market and after-hours prices, by symbol
	paper                            paperForm           // the live paper trading bar's order being made
	trading                          tradingState
	realTrade                        realTradingState
	autoAccounts                     map[string]*autoAccountState // strategy accounts, keyed by profile ID

	searchIdx         int
	searchReveal      bool
	searchShown       searchFilter
	visibleSearchHits []market.Ticker

	// tradesOf is where a footprint's trades come from: false for a market
	// without them. A field, for the tests.
	tradesOf func(sym string) (tradeFeed, bool)
	// derivsOf is where a perpetual's open interest comes from: false for a
	// market without it. A field, for the tests.
	derivsOf func(sym string) (derivSource, bool)
	// liqsOf is where a perpetual's liquidations come from, as derivsOf; liqs
	// are those followed, by market.
	liqsOf func(sym string) (liqSource, bool)
	liqs   map[string]*liqFeed
	// booksOf is where a market's whole order book streams from: false for
	// one without, whose panel polls. A field, for the tests.
	booksOf func(sym string) (bookStreamer, bool)
	// books are the order books streaming, by market: the panel's, and
	// those of the charts showing an order book kind.
	books map[string]*bookFeed

	// The drawings: the tool in hand, what is copied and on which market.
	tool    string
	nextID  int64
	clip    *drawing // what Ctrl+C copied, and on which market
	clipSym string
	// The column's text tools under 文字: their menu.
	textMenu           bool
	lineMenu, projMenu bool
	brushMenu, fibMenu bool // and those under 画笔 and 斐波那契回撤
	// The object tree: open.
	treeOpen bool

	// The indicators: the list to add them from and the dialog setting one,
	// with it as it was, for 取消.
	indList    bool
	indQuery   string
	indSeen    string
	indIdx     int
	indReveal  bool
	indFocus   bool
	indPage    string // the dialog's page: indPageFav, a category…; "" until it opens
	indDialog  bool
	indEditing bool
	indEdit    int64
	indBefore  indicator
	indTab     int // the settings dialog's tab: indTabs's place
	stratOpen  bool
	stratMenu  bool
	stratID    int64
	stratRange strategyRangeState // backtest date range and its cached result
	scr        screenerState
	mkt        mktState
	ob         orderBookState
	gex        gexState

	// A template or a workspace being named, to keep.
	tplNaming, tplFocus bool
	tplName             string
	wsNaming, wsFocus   bool
	wsName              string

	// A drawing's settings: the dialog, the drawing and its market's
	// drawings as they were, for 取消 and 撤销, the tab, and its points'
	// times as typed.
	drawDialog  bool
	drawEditing bool
	drawEdit    int64
	drawBefore  []drawing
	drawOpened  []drawing // and as the dialog opened, its defaults made plain
	drawTab     int
	ptTimes     map[string]*string

	// The user's scripts: the folder they are in (beside the settings
	// unless set), the words on the chart about them, those OpenBar saved
	// itself, and the editor.
	indDir  string
	notices []notice
	ownSave map[string]bool
	ed      *scriptEditor

	// The settings dialog: open, and the style and the language as they
	// were, for 取消, the 快期 account's and local API's too.
	dialog, editing  bool
	before           style
	oandaBefore      oandaSettings // the OANDA account as the settings opened, for 取消
	beforeTq         [2]string
	beforeAPI        bool
	beforeAPIPort    int
	apiPortInput     string
	settingsRevision int

	// The settings dialog's 下单确认 switches are inverted from the stored
	// skip flags; they are written back only when 确认 keeps the settings.
	confirmAll, confirmBuy, confirmSell, confirmClose, confirmStop, confirmCancel bool
	signalHookBefore                                                              bool
	signalWebhookBefore, signalMessageBefore                                      string
	langBefore                                                                    string
	lang                                                                          language
	page                                                                          int

	upd updates

	// The chart area's tabs: the one shown is a.cells, with set.Layout,
	// set.Active and set.Sync; the others keep their own charts and feeds
	// (see tabs.go). symTab is the tab the symbol search was opened for, -1
	// for the chart itself; opening is while the tabs' charts first ask for
	// their bars.
	tabs    []*tab
	symTab  int
	opening bool

	intra    *intraday // the days' minutes, double-clicked open; nil closed
	onCharts bool      // the pointer is over the charts, no dialog on top of them
	// menuDrawing is the drawing right-clicked, 0 for none: the menu puts it
	// over or under the others and the candles.
	menuDrawing int64

	// The price alerts: the dialog and its form, the ⊕ by the price axis,
	// each market's last price heard, for telling a crossing, and the
	// last alert's ID.
	alertsOpen bool
	af         alertForm

	// 转到日期: open, the date typed, what is wrong with it, and whether
	// its field takes the focus.
	gotoOpen        bool
	gotoText        string
	gotoErr         string
	gotoFocus       bool
	plus            plusState
	alertPrev       map[string]float64
	indAlertPrev    map[int64]float64
	indAlertSeen    map[int64]bool
	evaluatedAlerts []priceAlert
	indAlertSeries  map[int64]*series
	alertID         int64
	webhookHTTP     *http.Client // posts the alerts' webhooks

	// Per-symbol chart notes / trade journal: see notes.go.
	notesOpen  bool
	notesInput string
	notesFocus bool
	noteID     int64

	// Loopback-only local AI / agent HTTP JSON bridge: see agent_api.go.
	api     *localAPIServer
	apiErr  string
	apiAddr string

	// Strategy → live auto trading: see strategy_live.go. The arm flag is
	// per session only; seen holds the signal ids already mirrored.
	autoTrade         autoTradeRuntime
	autoRuns          []autoTradeRuntime // additional armed strategies (the primary is autoTrade)
	autoOrders        []autoOrderLog     // persisted strategy-mirrored orders, newest first
	autoOrdersLoaded  bool
	autoOrdersErr     string
	autoOrdersReadErr bool
	autoArchiveDate   string         // selected dated archive, empty = active journal
	autoArchiveOrders []autoOrderLog // rows loaded from the selected archive
	autoArchiveErr    string         // archive failures warn only; they never block entries
	autoHooks         []autoHookLog  // persisted webhook pushes, newest first
	autoHooksLoaded   bool
	autoHooksErr      string
	autoHooksReadErr  bool
	autoHookSeen      map[string]bool // signals already posted, deduped across frame and poll
	autoTab           int             // active tab of the strategy auto-trade dialog
	autoAddAccountID  string          // selected API account in the manager's add-strategy pane
	autoAddInterval   string          // interval filter in that pane, "" = all
	autoScrollTop     bool            // scroll the auto-trade dialog body back to the top on the next build (e.g. after adding a strategy)
	tradeNotifyOn     bool

	// What leaves the window, main.go's: a desktop notification, text and
	// a PNG put on the clipboard, and files saved where the user picks, name
	// suggested ("" when canceled). The tests keep them in.
	notifyDesktop func(title, body string)
	copyText      func(text string)
	copyImage     func(png []byte) error
	saveImage     func(name string, png []byte) (string, error)
	saveCSV       func(name string, data []byte) (string, error)
	saveXLSX      func(name string, data []byte) (string, error)
	syncer        syncer
}

func newApplication(set settings, file string, bin market.Binance, post func(func())) *application {
	set.Tabs = tabsOf(set) // settings from before the tabs have the one chart area
	tq := &market.TqSdk{HTTP: bin.HTTP}
	tq.SetLogin(set.TqUser, set.TqPass)
	a := &application{
		bin: bin, yahoo: market.NewYahoo(bin.HTTP), east: market.Eastmoney{HTTP: bin.HTTP}, tv: market.TVScan{HTTP: bin.HTTP},
		oanda: market.Oanda{HTTP: bin.HTTP, Token: set.Oanda.Token, Account: set.Oanda.Account, Live: set.Oanda.Live},
		bq:    market.Biquote{HTTP: bin.HTTP},
		tq:    tq, post: post, file: file, set: set,
		usFound: map[string][]market.Instrument{}, usNames: map[string]string{}, dayOpens: map[string]dayOpen{}, ext: map[string]extState{},
		zhFound: map[string][]market.Instrument{}, zhNames: map[string]string{},
		us: stockDir{file: "us-symbols.txt", parse: market.ParseUSList,
			fetch: func(ctx context.Context) ([]byte, error) { return market.USList(ctx, bin.HTTP) }},
		nse: stockDir{file: "nse-symbols.csv", parse: market.ParseNSEList,
			fetch: func(ctx context.Context) ([]byte, error) { return market.NSEList(ctx, bin.HTTP) }},
		bqFetch:        func(ctx context.Context) ([]byte, error) { return market.BiquoteList(ctx, bin.HTTP) },
		spawn:          func(f func()) { go f() },
		infos:          map[string]market.Symbol{},
		quotes:         map[string]market.Ticker{},
		ptTimes:        map[string]*string{},
		feeds:          map[string]*sharedFeed{},
		nextID:         maxDrawingID(set.Drawings),
		alertID:        maxAlertID(set.Alerts),
		noteID:         maxNoteID(set.Notes),
		alertPrev:      map[string]float64{},
		liqs:           map[string]*liqFeed{},
		indAlertPrev:   map[int64]float64{},
		indAlertSeen:   map[int64]bool{},
		indAlertSeries: map[int64]*series{},
		webhookHTTP:    &http.Client{Timeout: 15 * time.Second},
		notifyDesktop:  func(string, string) {},
		copyText:       func(string) {},
		copyImage:      func([]byte) error { return errors.New("no clipboard") },
		saveImage:      func(string, []byte) (string, error) { return "", nil },
		saveCSV:        func(string, []byte) (string, error) { return "", nil },
		saveXLSX:       func(string, []byte) (string, error) { return "", nil },
		icons:          newIcons("", bin.Icons, bin.Icon),
		lang:           ownLanguage(),
	}
	// Read the clients at call time: tests and proxies can replace them after
	// the application is built.
	a.allFetch = func(ctx context.Context) ([]market.Ticker, error) { return a.bin.Tickers(ctx) }
	a.oandaFetch = func(ctx context.Context) ([]byte, error) { return market.OandaList(ctx, bin.HTTP, a.oanda) }
	a.perpFetch = func(ctx context.Context) ([]market.Ticker, error) {
		return market.Exchanges[0].Perp(a.bin.HTTP).Tickers(ctx)
	}
	a.othersFetch = func(ctx context.Context) ([]market.Ticker, error) { return fetchOtherTickers(ctx, a.bin.HTTP) }
	a.tradesOf = func(sym string) (tradeFeed, bool) {
		tf, ok := a.feedOf(sym).(tradeFeed)
		return tf, ok
	}
	a.derivsOf = func(sym string) (derivSource, bool) {
		if !binancePerp(sym) {
			return nil, false
		}
		return market.Perp{HTTP: a.bin.HTTP}, true
	}
	a.liqsOf = func(sym string) (liqSource, bool) {
		if !binancePerp(sym) {
			return nil, false
		}
		return market.Perp{HTTP: a.bin.HTTP}, true
	}
	a.booksOf = func(sym string) (bookStreamer, bool) {
		bs, ok := a.feedOf(sym).(bookStreamer)
		return bs, ok
	}
	a.books = map[string]*bookFeed{}
	for _, ts := range set.Tabs {
		t := &tab{tabSettings: ts}
		if len(ts.Charts) == 0 { // a tab the file left empty
			t.Charts = []chartSettings{{Symbol: "BTCUSDT", Interval: "1h"}}
		}
		for _, cs := range t.Charts {
			t.cells = append(t.cells, newCell(cloneChart(cs), set.Chart))
		}
		a.tabs = append(a.tabs, t)
	}
	a.cells = a.tabs[set.Tab].cells
	a.symTab = -1
	a.active, a.maxed = min(max(set.Active, 0), len(a.cells)-1), -1
	a.cell = a.activeCell()
	a.restoreAutoRuns()
	a.post = func(fn func()) { post(func() { fn(); a.publishUI() }) }
	return a
}

func maxDrawingID(all map[string][]drawing) (id int64) {
	for _, ds := range all {
		for _, d := range ds {
			id = max(id, d.ID)
		}
	}
	return id
}

func (a *application) start() {
	// A day-old price step is still right. Load them before the charts and
	// the quotes start so neither asks the exchange for symbols we know.
	if refresh := a.loadSymbolInfoCache(); len(refresh) > 0 {
		a.spawn(func() {
			ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
			defer cancel()
			a.lookup(ctx, refresh)
		})
	}
	// Load the tab on screen first. The other tabs' charts wait until it has
	// its first bars: opening sixteen charts at once crowds the connection and
	// holds back the four the user is actually looking at. A tab still loads
	// the moment it is shown, through keepTabFed.
	a.opening = true
	if a.set.Tab >= 0 && a.set.Tab < len(a.tabs) {
		a.openTab(a.tabs[a.set.Tab])
	}
	a.opening = false
	a.openHiddenTabs()
	a.watchQuotes()
	a.loadAll()
	a.loadPerps()
	a.loadExchanges()
	a.loadStocks()
	a.loadOanda()
	a.loadBiquote()
	a.loadIcons(false)
	a.spawn(a.syncClock)
	a.watchUpdates()
	a.watchScripts()
	a.watchSync()
	a.resumeRealTradingProtection()
	if a.set.LocalAPI {
		a.syncLocalAPI()
	}
}

// openTab asks for the bars of a tab's charts, the tabs not shown too: they
// follow their markets while another shows.
func (a *application) openTab(t *tab) {
	for _, c := range t.cells[:min(len(t.cells), layoutCells(t.Layout))] {
		if c.symbol == "" { // a blank tab, its market not chosen yet
			continue
		}
		a.on(c, func() { a.open(c.symbol, c.interval) })
	}
}

// hiddenTabDelay staggers the startup feeds of the tabs behind the one on
// screen, letting the visible charts ask for their bars first.
var hiddenTabDelay = 150 * time.Millisecond

// openHiddenTabs feeds the tabs that were not on screen at startup, a little
// apart, so their requests do not crowd out the tab the user sees first. Each
// chart is checked when its turn comes: a tab the user has since switched to
// is already fed by keepTabFed, and a chart whose market changed is left to
// whatever the user did with it.
func (a *application) openHiddenTabs() {
	shown := a.set.Tab
	var pending []*cell
	for i, t := range a.tabs {
		if i == shown {
			continue
		}
		for _, c := range t.cells[:min(len(t.cells), layoutCells(t.Layout))] {
			if c.symbol != "" && c.share == nil {
				pending = append(pending, c)
			}
		}
	}
	for i, c := range pending {
		a.spawn(func() {
			// Stagger by a fraction of a second per chart, after the shown
			// tab's first request has had time to go out.
			time.Sleep(time.Duration(i+1) * hiddenTabDelay)
			a.post(func() {
				if c.share != nil || c.symbol == "" {
					return // the user got here first
				}
				a.on(c, func() { a.open(c.symbol, c.interval) })
			})
		})
	}
}

// shutdown cancels background scans, compare streams, order book polling, and the local API server when the window closes.
func (a *application) shutdown() {
	for _, cl := range a.allCells() {
		a.on(cl, a.park)
	}
	for sym, f := range a.books {
		f.stop()
		delete(a.books, sym)
	}
	for sym, f := range a.liqs {
		f.stop()
		delete(a.liqs, sym)
	}
	if a.stopWatch != nil {
		a.stopWatch()
		a.stopWatch = nil
	}
	a.closeScreener()
	a.stopOrderBook()
	a.stopGEX()
	a.stopLocalAPI()
	a.stopTrading()
	a.shutdownRealTrading()
}

// refreshQuoteContext follows the markets whose session opens or extended prices are shown.
func (a *application) refreshQuoteContext() {
	sym := a.activeCell().symbol
	syms := append(append(a.watchedSymbols(), sym), a.tabSymbols()...)
	day := a.dayStart(time.Now())
	maps.DeleteFunc(a.dayOpens, func(_ string, o dayOpen) bool { return o.day != day })
	a.askDayOpens(syms)
	a.askExtended(sym)
	const extLimit = 128
	if len(a.ext) > extLimit {
		keep := make(map[string]bool, len(syms))
		for _, s := range syms {
			keep[s] = true
		}
		for _, c := range a.allCells() {
			keep[c.symbol] = true
		}
		maps.DeleteFunc(a.ext, func(s string, _ extState) bool { return !keep[s] })
	}
}

// save writes the settings, the charts' as they are. While the settings
// dialog is open the chart is saved as it was: what the dialog shows is
// 确认's to keep.
func (a *application) save() {
	a.syncIndicatorAlerts()
	if a.chartContext != nil {
		a.refreshQuoteContext()
		a.on(a.activeCell(), a.strategySignalHook)
		a.syncBooks()
		a.syncLiqs()
		for _, cl := range a.cells {
			if cl.chartEl.Valid() {
				a.on(cl, a.syncChart)
				cl.legendRevision.Set(cl.legendRevision.Peek() + 1)
				cl.repaintData()
			}
		}
	}
	defer a.publishUI()
	a.refreshWatch()
	if err := saveSettings(a.file, a.current()); err != nil {
		a.saveErr = err.Error()
		if !a.saveRetry {
			a.saveRetry = true
			a.spawn(func() {
				time.Sleep(5 * time.Second)
				a.post(func() {
					a.saveRetry = false
					if a.saveErr != "" {
						a.save()
					}
				})
			})
		}
		return
	}
	a.saveErr = ""
	a.pushSoon()
}

// current are the settings to keep, the charts' as they are.
func (a *application) current() settings {
	if a.opening {
		return a.set
	}
	a.set.Charts = make([]chartSettings, len(a.cells))
	for i, c := range a.cells {
		a.set.Charts[i] = c.saved()
	}
	a.set.Active = a.active
	a.captureTab()
	a.captureAutoRuns()
	a.rememberRealStops()
	a.rememberRealSize()
	s := a.set
	if a.editing {
		s.Chart = a.before
	}
	if a.indEditing {
		s.Charts = slices.Clone(s.Charts)
		inds := slices.Clone(s.Charts[s.Active].Indicators)
		for i, ind := range inds {
			if ind.ID == a.indEdit {
				inds[i] = cloneIndicator(a.indBefore)
				break
			}
		}
		s.Charts[s.Active].Indicators = inds
		s.Tabs = slices.Clone(s.Tabs)
		s.Tabs[s.Tab].Charts = s.Charts
	}
	if a.drawEditing {
		s.Drawings = maps.Clone(s.Drawings)
		s.Drawings[a.symbol] = cloneDrawings(a.drawBefore)
	}
	return s
}

// open shows sym in bars of iv, keeping the zoom; the bars come from the
// feed another cell has for them, if one does.
func (a *application) open(sym, iv string) {
	if secondsKey(iv) && !a.hasSeconds(sym) { // a market without seconds' bars shows minutes'
		iv = "1m"
	}
	a.park()
	a.ctx, a.stop = context.WithCancel(context.Background())
	if sym != a.symbol { // undo stays with the market it was done on
		a.undo, a.redo, a.lastEdit = nil, nil, ""
	}
	a.symbol, a.interval = sym, iv
	a.bars, a.loading, a.older, a.atStart, a.err, a.stream, a.drag = nil, true, false, false, "", connecting, dragNone
	a.replay, a.ruler, a.glide = replayState{}, ruler{}, glide{} // a replay is of the bars it cut
	// Held, the axis is fixed with no range yet: the first frame with bars gives it.
	a.scale = prices{manual: a.set.Chart.HoldScale}
	clear(a.paneViews)
	a.sel, a.creating = 0, nil
	a.olderFailed = time.Time{}
	a.pendingFit, a.gotoAt = "", 0
	a.view.offset = a.home()
	beforeCompares := len(a.compares)
	a.compares = slices.DeleteFunc(a.compares, func(cs *compareSeries) bool { return cs.Symbol == sym })
	if beforeCompares > 0 && len(a.compares) == 0 {
		a.restoreCompareScale()
	}
	if !a.opening { // starting up: the settings on disk are already this
		a.save()
	}
	a.loadCompares()
	if a.cell == a.activeCell() {
		a.syncOrderBook()
		a.syncGEX()
	}
	key := a.feedKey(sym, iv)
	if a.joinFeed(key) {
		return
	}
	ctx, stop := context.WithCancel(context.Background())
	f := &sharedFeed{key: key, stop: stop, cells: []*cell{a.cell}}
	a.feeds[key], a.share = f, f
	feed := a.barFeed(sym)
	_, known := a.infos[sym]
	a.spawn(func() { a.feed(ctx, f, feed, sym, iv, !known) })
	if fu, ok := feed.(market.Funder); ok && market.IsPerp(sym) {
		a.spawn(func() { a.followFunding(ctx, f, fu, sym) })
	}
}

// park stops the cell's requests: what is on its way, and its feed unless
// another cell takes it. The cell keeps its market, for showing it again.
func (a *application) park() {
	a.gen++ // Discard callbacks already posted by the old subscriptions.
	if a.stop != nil {
		a.stop()
		a.stop = nil
	}
	a.stopCompares()
	a.stopLiqMap()
	a.stopDerivs()
	if a.fp != nil {
		a.saveFootprint(a.fp)
		a.fp.stop()
		a.fp = nil
	}
	if a.sp != nil {
		a.sp.stop()
		a.sp = nil
	}
	a.leaveFeed()
}

// followFunding asks for the perpetual's mark price and funding every half
// minute while it is on a chart.
func (a *application) followFunding(ctx context.Context, f *sharedFeed, perp market.Funder, sym string) {
	var hours float64 // how many hours apart it settles, where the exchange tells it
	if fh, ok := perp.(interface {
		FundingHours(context.Context, string) (float64, error)
	}); ok {
		hours, _ = fh.FundingHours(ctx, sym)
	}
	for {
		got, err := perp.Funding(ctx, sym)
		got.Hours = hours
		if err == nil {
			a.postStream(sym, nil, func() {
				a.each(f, func() { a.funding, a.fundingOf = got, sym })
			})
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(30 * time.Second):
		}
	}
}

// Startup asks the venue for a short first page so the chart appears in about
// a second even when the connection is slow, then fetches the older bars in
// the background. A full page up front can take ten seconds on a slow route.
const (
	firstPageBars = 300
	fullPageBars  = 1000
)

// feed loads the newest page, then follows the live bar, reconnecting with a
// growing pause and filling in what it missed meanwhile, for the cells f
// feeds. A first page that does not come ends it, and the next cell to
// show the market starts another.
func (a *application) feed(ctx context.Context, f *sharedFeed, feed market.Feed, sym, iv string, needInfo bool) {
	if needInfo {
		go a.lookup(ctx, []string{sym})
	}
	bars, err := feed.Klines(ctx, sym, iv, 0, firstPageBars)
	if ctx.Err() != nil {
		return
	}
	a.postStream(sym, nil, func() {
		if err != nil && a.feeds[f.key] == f {
			delete(a.feeds, f.key)
		}
		page := &feedPage{bars: slices.Clone(bars)}
		a.each(f, func() {
			a.loading = false
			if err != nil {
				a.err = shorten(errText(err), 160)
				return
			}
			a.feedPage, a.bars, a.atStart = page, page.bars, len(bars) < firstPageBars
			a.historyChanged()
			if a.cell == a.activeCell() {
				a.strategySignalHook()
			}
		})
		if err == nil {
			a.seedIndicatorAlerts(sym, iv, bars)
		}
	})
	if err != nil {
		return
	}
	pause := time.Second
	for {
		heard := false
		feed.Stream(ctx, sym, iv, func(bar market.Bar, closed bool, _ int64) {
			heard = true
			a.postStream(sym, nil, func() {
				a.receiveBars(f, []market.Bar{bar}, false)
				var liveBars []market.Bar
				a.each(f, func() {
					a.stream = live
					if a.cell == a.activeCell() {
						a.strategySignalHook()
					}
					liveBars = a.live()
					// The watchlist's quote keeps up with the chart's newest bar.
					if q, ok := a.quotes[sym]; ok && bar.T == liveBars[len(liveBars)-1].T && a.fresherThanQuote(bar) {
						q.Last = bar.C
						a.quotes[sym] = q
						a.refreshWatch()
					}
				})
				a.onPrice(sym, bar.C)
				if len(liveBars) > 0 {
					a.checkIndicatorAlerts(sym, iv, liveBars, closed)
				}
			})
		})
		if ctx.Err() != nil {
			return
		}
		if heard {
			pause = time.Second
		}
		a.postStream(sym, nil, func() {
			a.each(f, func() { a.stream = reconnecting })
		})
		select {
		case <-ctx.Done():
			return
		case <-time.After(pause):
		}
		pause = min(pause*2, 30*time.Second)
		if got, err := feed.Klines(ctx, sym, iv, 0, 1000); err == nil && len(got) > 0 {
			a.postStream(sym, nil, func() {
				a.receiveBars(f, got, true)
			})
		}
	}
}

// receiveBars merges each feed-owned page once. A cell that loaded an older
// page has a different start, and a replay displays its own cut of the page.
func (a *application) receiveBars(f *sharedFeed, got []market.Bar, refetch bool) {
	var bricks map[*cell]int
	if a.set.Chart.Type == "renko" {
		for _, c := range f.cells {
			if c.view.offset < 0 && !c.replay.active && (c.feedPage != nil || refetch) {
				if bricks == nil {
					bricks = make(map[*cell]int)
				}
				a.on(c, func() { before, _ := a.displayBars(); bricks[c] = len(before) })
			}
		}
	}
	f.revision++
	for _, c := range f.cells {
		a.on(c, func() {
			p := c.feedPage
			if p == nil && !refetch {
				a.addBars(got)
			} else {
				if p == nil {
					p = &feedPage{bars: c.live()}
					c.feedPage = p
				}
				p.update(f.revision, got, refetch)
				switch {
				case p.reset:
					c.replay, c.glide = replayState{}, glide{}
					c.bars, c.atStart, c.view.offset = p.bars, len(got) < 1000, a.home()
				case c.replay.active:
					c.replay.full = p.bars
				default:
					c.bars = p.bars
					a.scrollAfterMerge(p.added, bricks[c])
				}
			}
			if a.set.Chart.Type == "renko" && c.view.offset < 0 && !slices.Contains(a.cells, c) {
				c.dispCache = displayBarCache{}
			}
		})
	}
}

// addBars merges bars from the stream or a refetch. Looking at the past, the
// view stays put; looking at the newest bar, it follows new ones. In a
// replay they go behind the cut, shown once it ends.
func (a *application) addBars(got []market.Bar) {
	if a.replay.active {
		a.replay.full, _ = merge(a.replay.full, got)
		return
	}
	renkoScrolled := a.view.offset < 0 && a.set.Chart.Type == "renko"
	beforeN := 0
	if renkoScrolled {
		beforeBars, _ := a.displayBars()
		beforeN = len(beforeBars)
	}
	var added int
	a.bars, added = merge(a.bars, got)
	a.scrollAfterMerge(added, beforeN)
}

func (a *application) scrollAfterMerge(added, beforeN int) {
	if a.view.offset < 0 {
		if a.set.Chart.Type == "renko" {
			if beforeN > 0 {
				afterBars, _ := a.displayBars()
				added = len(afterBars) - beforeN
			} else {
				added = 0
			}
		}
		a.view.offset -= float32(added)
	}
}

// manualScale fixes the price axis at the prices on screen, for scaling or
// moving them by hand; false before a frame has shown any.
func (a *application) manualScale() bool { return holdPrices(&a.scale, a.shown) }

// holdPrices fixes sc, unless set by hand already, at shown, the prices on
// screen; false before a frame has shown any.
func holdPrices(sc *prices, shown prices) bool {
	if !sc.manual {
		if shown.hi <= shown.lo {
			return false
		}
		*sc = prices{manual: true, lo: shown.lo, hi: shown.hi}
	}
	return true
}

// loadOlder fetches the page before the first bar once the view nears it;
// not in a replay, whose cut counts from the first bar.
func (a *application) loadOlder() {
	if !a.replay.active {
		a.loadOlderCompares()
	}
	bars, _ := a.displayBars()
	n := len(bars)
	if n == 0 || a.replay.active || a.loading || a.older || a.atStart || a.plotW <= 0 || time.Since(a.olderFailed) < 5*time.Second {
		return
	}
	v := a.view
	a.clampView(&v, a.plotW, n)
	if from, _ := v.span(a.plotW, n); from > 200 {
		return
	}
	a.older = true
	c, ctx, gen, sym, iv, end, feed := a.cell, a.ctx, a.gen, a.symbol, a.interval, a.bars[0].T-1, a.barFeed(a.symbol)
	a.spawn(func() {
		got, err := feed.Klines(ctx, sym, iv, end, 1000)
		a.postStream(sym, c, func() {
			if gen != c.gen {
				return
			}
			a.on(c, func() {
				a.olderCame(got, err)

			})
		})
	})
}

// olderCame puts the page before the first bar in front of it.
func (a *application) olderCame(got []market.Bar, err error) {
	a.older = false
	if err == nil {
		defer a.historyChanged()
	}
	if a.replay.active { // asked before the cut: asked again after the replay
		return
	}
	if err != nil {
		a.olderFailed = time.Now()
		return
	}
	a.atStart = len(got) < fullPageBars
	if len(a.bars) > 0 {
		got = got[:sort.Search(len(got), func(i int) bool { return got[i].T >= a.bars[0].T })]
	}
	if len(got) == 0 {
		return
	}
	var edgeT int64
	pinRenko := a.set.Chart.Type == "renko" && a.view.offset < 0 && len(a.bars) > 0
	if pinRenko {
		if before, _ := a.displayBars(); len(before) > 0 {
			v := a.view
			if a.plotW > 0 {
				a.clampView(&v, a.plotW, len(before))
			}
			edgeT = timeAt(before, v.right(len(before)), a.intervalMs())
		} else {
			pinRenko = false
		}
	}
	a.bars = append(got, a.bars...)
	if a.share != nil {
		a.feedPage = &feedPage{bars: a.bars}
	}
	if pinRenko {
		if after, _ := a.displayBars(); len(after) > 0 {
			a.view.offset = indexAt(after, edgeT, a.intervalMs()) - float32(len(after)-1)
			if a.plotW > 0 {
				a.clampView(&a.view, a.plotW, len(after))
			}
		}
	}
}

// watchQuotes follows the watchlist's prices and those alerts watch,
// restarting when they change: Binance's pairs on its stream, futures and
// stocks from Yahoo.
func (a *application) watchQuotes() {
	if a.stopWatch != nil {
		a.stopWatch()
	}
	ctx, stop := context.WithCancel(context.Background())
	a.stopWatch = stop
	list := a.quotedSymbols()
	if len(list) == 0 {
		return
	}
	var missing []string
	for _, s := range list {
		if _, ok := a.infos[s]; !ok {
			missing = append(missing, s)
		}
	}
	if len(missing) > 0 {
		a.spawn(func() { a.lookup(ctx, missing) })
	}
	for _, group := range byFeed(list) {
		feed := a.feedOf(group[0])
		a.spawn(func() { a.follow(ctx, feed, group) })
	}
}

// follow passes on the quotes of list at most twice a second, each time
// all that came in since, reconnecting with
// a growing pause until ctx ends.
// Timers for quote batching and search debouncing (overridable in tests).
var (
	followFlushDelay = 500 * time.Millisecond
	searchUSDelay    = 200 * time.Millisecond
	searchZhDelay    = 150 * time.Millisecond
)

func (a *application) follow(ctx context.Context, feed market.Feed, list []string) {
	var mu sync.Mutex
	pending := map[string]market.Ticker{}
	var timer *time.Timer
	send := func() {
		mu.Lock()
		batch := pending
		pending, timer = map[string]market.Ticker{}, nil
		mu.Unlock()
		if len(batch) > 0 {
			a.post(func() {
				maps.Copy(a.quotes, batch)
				a.refreshWatch()
				for _, t := range batch {
					a.onPrice(t.Symbol, t.Last)
				}
			})
		}
	}
	pause := time.Second
	for {
		heard := false
		feed.Watch(ctx, list, func(t market.Ticker) {
			heard = true
			mu.Lock()
			pending[t.Symbol] = t
			if timer == nil {
				timer = time.AfterFunc(followFlushDelay, send)
			}
			mu.Unlock()
		})
		if heard {
			pause = time.Second
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(pause):
		}
		pause = min(pause*2, 30*time.Second)
	}
}

// findings are what the search shows for query: Binance's pairs, the
// futures and the US stocks. Asked every frame, it searches once a query.
func (a *application) findings(query string, limit int) []market.Ticker {
	hits := a.foundFor(query).hits
	return hits[:min(len(hits), limit)]
}

// foundFor is what the search finds for query, all of it best first and by
// section, searched once a query.
func (a *application) foundFor(query string) *foundCache {
	q := strings.TrimSpace(query)
	f := &a.found
	var watch []string
	if q == "" {
		watch = a.watchedSymbols()
	}
	if !f.done || f.q != q || f.gen != a.searchGen || !slices.Equal(f.watch, watch) {
		pairs := slices.Concat(a.all, a.perps, a.others)
		if q == "" {
			hits := browseHits(pairs, watch, a.oandaList, a.bqList)
			*f = foundCache{done: true, gen: a.searchGen, watch: slices.Clone(watch), hits: hits, groups: groupHits(hits, a.oandaKinds, a.bqKinds)}
			return f
		}
		local := localMarkets
		if in, ok := market.CnContract(q); ok { // a month of China's futures: au2606
			local = slices.Concat(local, []market.Instrument{in})
		}
		if in, ok := market.B3Share(q); ok { // a B3 ticker: petr4
			local = slices.Concat(local, []market.Instrument{in})
		}
		hits := searchAll(q, pairs, slices.Concat(local, a.oandaList, a.bqList, a.nse.list), a.stocksFor(q), a.zhFound[q], math.MaxInt)
		*f = foundCache{done: true, q: q, gen: a.searchGen, hits: hits, groups: groupHits(hits, a.oandaKinds, a.bqKinds)}
	}
	return f
}

// stocksFor is the US stocks the search looks through: Nasdaq's list, or
// until it is in, the popular ones and what Yahoo found for q.
func (a *application) stocksFor(q string) []market.Instrument {
	if a.us.list != nil {
		return a.us.list
	}
	return market.WithPopular(slices.Clone(a.usFound[q]))
}

// loadSymbolInfoCache puts yesterday's price steps in place before the first
// quote request. It reports the watched symbols that need a background
// refresh when the file is older than a day; a fresh file needs none.
func (a *application) loadSymbolInfoCache() []string {
	cached, ok, fresh := a.readSymbolCache(a.marketCacheFile("symbol-info.json"))
	if !ok {
		return nil
	}
	for name, sym := range cached {
		a.infos[name] = sym
	}
	if fresh {
		return nil
	}
	var refresh []string
	for _, name := range a.quotedSymbols() {
		if _, ok := cached[name]; ok {
			refresh = append(refresh, name)
		}
	}
	return refresh
}

// A stockDir is an exchange's list of stocks the search looks through on
// the computer, kept in the cache folder.
type stockDir struct {
	file    string // its copy's name in the cache folder
	fetch   func(context.Context) ([]byte, error)
	parse   func([]byte) ([]market.Instrument, error)
	list    []market.Instrument
	byID    map[string]int // where in list each ID is
	loading bool
	failed  time.Time // when the list last did not come
}

// loadStocks reads the lists of stocks, Nasdaq's and the NSE's.
func (a *application) loadStocks() {
	a.loadDir(&a.us)
	a.loadDir(&a.nse)
}

// loadDir reads d's list from the cache folder or, a week old or missing,
// from the exchange, keeping the old one if the exchange does not answer.
func (a *application) loadDir(d *stockDir) {
	if d.list != nil || d.loading || time.Since(d.failed) < iconRetry {
		return
	}
	d.loading = true
	file, fetch, parse := "", d.fetch, d.parse
	if a.icons.dir != "" {
		file = filepath.Join(a.icons.dir, d.file)
	}
	a.spawn(func() {
		var list []market.Instrument
		fresh := false
		if fi, err := os.Stat(file); file != "" && err == nil {
			if data, err := os.ReadFile(file); err == nil {
				list, _ = parse(data)
				fresh = list != nil && time.Since(fi.ModTime()) < iconListAge
			}
		}
		if !fresh {
			ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
			data, err := fetch(ctx)
			cancel()
			if err == nil {
				if got, err := parse(data); err == nil {
					list = got
					if file != "" {
						writeFile(file, data)
					}
				}
			}
		}
		byID := make(map[string]int, len(list))
		for i, in := range list {
			byID[in.ID] = i
		}
		a.post(func() {
			defer a.publishUI()
			d.loading = false
			if list == nil {
				d.failed = time.Now()
				return
			}
			d.list, d.byID = list, byID
			a.searchGen++
		})
	})
}

// applyOanda takes the settings' token, account and hosts. A list read with
// the one before is dropped: another account has other markets.
func (a *application) applyOanda() {
	a.oanda.Token, a.oanda.Account, a.oanda.Live = a.set.Oanda.Token, strings.TrimSpace(a.set.Oanda.Account), a.set.Oanda.Live
	a.oandaList, a.oandaByID, a.oandaKinds = nil, nil, nil
	a.oandaFailed = time.Time{}
	// A load for the old account may still be out: let the new one run, and
	// ignore the old answer when it comes back.
	a.oandaGen++
	a.oandaLoading = false
	a.searchGen++
	a.loadOanda()
	a.watchQuotes()
}

// oandaAccountOK tells an account number OANDA hands out from anything else:
// digits and dashes, as 101-001-1234567-001 reads. The account names a cache
// file and rides in OANDA's URLs, so nothing else is taken: a ".." in it would
// write the cache outside the folder it belongs in. Its groups are not fixed,
// so the shape is not either: accounts run from seven digits to eight between
// the dashes.
func oandaAccountOK(s string) bool {
	if len(s) < 12 || len(s) > 24 {
		return false
	}
	for i := 0; i < len(s); i++ {
		if c := s[i]; (c < '0' || c > '9') && c != '-' {
			return false
		}
	}
	return true
}

// loadOanda reads the markets the OANDA account has from the cache folder or,
// a day old or missing, from OANDA, keeping the old one if it does not answer.
// With no token, or an account that does not read as one, there is nothing to
// ask.
func (a *application) loadOanda() {
	if a.oandaList != nil || a.oandaLoading || a.oanda.Token == "" || !oandaAccountOK(a.oanda.Account) || time.Since(a.oandaFailed) < iconRetry {
		return
	}
	a.oandaLoading = true
	gen := a.oandaGen
	file, fetch := "", a.oandaFetch
	if a.icons.dir != "" {
		file = filepath.Join(a.icons.dir, "oanda-symbols-"+a.oanda.Account+".json")
	}
	a.spawn(func() {
		var list []market.Instrument
		var kinds map[string]string
		fresh := false
		if fi, err := os.Stat(file); file != "" && err == nil {
			if data, err := os.ReadFile(file); err == nil {
				list, kinds, _ = market.ParseOandaList(data)
				fresh = list != nil && time.Since(fi.ModTime()) < iconListAge
			}
		}
		if !fresh {
			ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
			data, err := fetch(ctx)
			cancel()
			if err == nil {
				if got, gotKinds, err := market.ParseOandaList(data); err == nil {
					list, kinds = got, gotKinds
					if file != "" {
						writeFile(file, data)
					}
				}
			}
		}
		byID := make(map[string]int, len(list))
		for i, in := range list {
			byID[in.ID] = i
		}
		a.post(func() {
			if gen != a.oandaGen { // the account changed while this was loading
				return
			}
			a.oandaLoading = false
			if list == nil {
				a.oandaFailed = time.Now()
				return
			}
			a.oandaList, a.oandaByID, a.oandaKinds = list, byID, kinds
			a.searchGen++
		})
	})
}

// loadBiquote reads the markets biquote quotes from the cache folder or, a
// day old or missing, from biquote, keeping the old one if it does not answer.
func (a *application) loadBiquote() {
	if a.bqList != nil || a.bqLoading || time.Since(a.bqFailed) < iconRetry {
		return
	}
	a.bqLoading = true
	file, fetch := "", a.bqFetch
	if a.icons.dir != "" {
		file = filepath.Join(a.icons.dir, "biquote-symbols.json")
	}
	a.spawn(func() {
		var list []market.Instrument
		var kinds map[string]string
		fresh := false
		if fi, err := os.Stat(file); file != "" && err == nil {
			if data, err := os.ReadFile(file); err == nil {
				list, kinds, _ = market.ParseBiquoteList(data)
				fresh = list != nil && time.Since(fi.ModTime()) < iconListAge
			}
		}
		if !fresh {
			ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
			data, err := fetch(ctx)
			cancel()
			if err == nil {
				if got, gotKinds, err := market.ParseBiquoteList(data); err == nil {
					list, kinds = got, gotKinds
					if file != "" {
						writeFile(file, data)
					}
				}
			}
		}
		byID := make(map[string]int, len(list))
		for i, in := range list {
			byID[in.ID] = i
		}
		a.post(func() {
			a.bqLoading = false
			if list == nil {
				a.bqFailed = time.Now()
				return
			}
			a.bqList, a.bqByID, a.bqKinds = list, byID, bqSectionsOf(kinds)
			a.searchGen++
		})
	})
}

// searchUS asks Yahoo for the US stocks query names, a moment after the
// typing stops, while Nasdaq's list is not in. Answers are kept by query.
func (a *application) searchUS(query string) {
	q := strings.TrimSpace(query)
	if q == "" || a.us.list != nil || a.usFound[q] != nil || a.usAsking == q {
		return
	}
	a.usAsking = q
	a.spawn(func() {
		time.Sleep(searchUSDelay)
		a.post(func() {
			defer a.publishUI()
			if a.searchQuery() != q { // typed on: that query asks
				if a.usAsking == q {
					a.usAsking = ""
				}
				return
			}
			a.spawn(func() {
				ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
				defer cancel()
				found, err := a.yahoo.Search(ctx, q)
				a.post(func() {
					defer a.publishUI()
					if a.usAsking == q {
						a.usAsking = ""
					}
					if err != nil {
						return // asked again when the query changes back
					}
					if len(a.usFound) > 200 {
						clear(a.usFound)
					}
					a.usFound[q] = append([]market.Instrument{}, found...)
					for _, in := range found {
						a.usNames[in.ID] = in.Name
					}
					a.searchGen++
				})
			})
		})
	})
}

// searchZh asks Eastmoney's search for the stocks a query in Chinese names
// (闪迪, 海力士, 国电电力, 丰田) or digits (600795, 00700, 7203) finds, US
// stocks, A shares, Hong Kong's, Korea's and Japan's, a moment after the
// typing stops. Answers
// are kept by query; one that did not come is asked again when the query
// comes back.
func (a *application) searchZh(query string) {
	q := strings.TrimSpace(query)
	if !market.HasHan(q) && !codeQuery(q) || a.zhFound[q] != nil || a.zhAsking == q {
		return
	}
	a.zhAsking = q
	a.spawn(func() {
		time.Sleep(searchZhDelay)
		a.post(func() {
			defer a.publishUI()
			if a.searchQuery() != q { // typed on: that query asks
				if a.zhAsking == q {
					a.zhAsking = ""
				}
				return
			}
			a.spawn(func() {
				ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
				defer cancel()
				got, err := a.east.Suggest(ctx, q, 30)
				a.post(func() {
					defer a.publishUI()
					if a.zhAsking == q {
						a.zhAsking = ""
					}
					if err != nil {
						return
					}
					if len(a.zhFound) > 200 {
						clear(a.zhFound)
					}
					found := append([]market.Instrument{}, market.Found(got)...)
					a.zhFound[q] = found
					for _, in := range found {
						if in.Alias != "" {
							a.zhNames[in.ID] = in.Alias
						}
					}
					a.searchGen++
				})
			})
		})
	})
}

// codeQuery is whether q is a stock's code in digits, three or more: an A
// share's 600795, Hong Kong's 00700.
func codeQuery(q string) bool {
	return len(q) >= 3 && !strings.ContainsFunc(q, func(r rune) bool { return r < '0' || r > '9' })
}

// foundCache is the search's last results, for the query, the generation of
// what it looked through and how many it wanted.
type foundCache struct {
	done   bool
	q      string
	gen    int
	watch  []string
	hits   []market.Ticker
	groups []hitGroup
}

// A hitGroup is the search's findings in a section of the watchlist's.
type hitGroup struct {
	sec  watchSection
	hits []market.Ticker // best first
}

// groupHits parts hits, best first, by section, the section of the best
// first: typing btc puts the coins first, nvda the stocks. kinds file a
// venue's markets under its own sections: OANDA's pairs, indices and CFDs,
// Biquote's kinds.
func groupHits(hits []market.Ticker, kinds ...map[string]string) []hitGroup {
	var out []hitGroup
	at := map[string]int{}
	for _, h := range hits {
		key := sectionOf(h.Symbol)
		for _, m := range kinds {
			if kind := m[h.Symbol]; kind != "" {
				key = kind
			}
		}
		i, ok := at[key]
		if !ok {
			i, at[key] = len(out), len(out)
			sec := watchSection{key: key, label: sectionLabel(key)}
			if j := slices.IndexFunc(sections, func(s watchSection) bool { return s.key == key }); j >= 0 {
				sec = sections[j]
			}
			out = append(out, hitGroup{sec: sec})
		}
		out[i].hits = append(out[i].hits, h)
	}
	return out
}

// popularByID are the popular US markets by ID, for their names before
// Nasdaq's list is in.
var popularByID = func() map[string]market.Instrument {
	m := map[string]market.Instrument{}
	for _, in := range market.PopularOnly() {
		m[in.ID] = in
	}
	return m
}()

// localMarkets are the markets the search finds without asking anyone,
// beside the pairs and the stocks: the futures, the currency pairs and the
// indices, by code and by Chinese name.
var localMarkets = slices.Concat(market.Futures, market.CnFutures, market.Forex, market.Indices)

// feedOf is where sym's bars come from: Yahoo for CME futures, US, Korean
// and Japanese stocks, the VIX, the Nikkei 225 and currency pairs, Eastmoney for A shares and Hong
// Kong's, Shinnytech's (TqSdk) for China's futures, its exchange for a coin's.
func (a *application) feedOf(sym string) market.Feed {
	switch {
	case market.IsYahoo(sym):
		return a.yahoo
	case market.IsEastmoney(sym):
		return a.east
	case market.IsCnFuture(sym):
		return a.tq
	case market.IsOanda(sym):
		return a.oanda
	case market.IsBiquote(sym):
		return a.bq
	}
	ex, _ := market.ExchangeOf(sym)
	return ex.Feed(a.bin.HTTP, sym)
}

// hasSeconds is whether sym's feed has bars of seconds: Binance's spot
// pairs alone, of all the feeds, have them (#113).
func (a *application) hasSeconds(sym string) bool {
	_, ok := a.feedOf(sym).(market.Binance)
	return ok
}

// secondsKey is whether key is a bar size of seconds.
func secondsKey(key string) bool {
	m, ok := market.ParseInterval(key)
	return ok && m.Unit == 's'
}

// barFeed is where sym's bars come from, asking for minutes in place of
// 分时: its own bar size, and the feed as it is, for every other.
func (a *application) barFeed(sym string) market.Feed {
	return intradayFeedOf(a.barFeedOf(sym), a.interval)
}

// barFeedOf is where sym's bars come from, as the chart shows them: a
// future's in the regular trading hours only when the settings say. It reads
// the settings, so it is called on the main thread and the feed handed on.
func (a *application) barFeedOf(sym string) market.Feed {
	if market.IsYahoo(sym) {
		y := a.yahoo
		y.RTH, y.ETH = a.set.FuturesRTH, a.set.StocksETH
		return y
	}
	if market.IsEastmoney(sym) {
		e := a.east
		e.Raw = a.set.Unadjusted
		return e
	}
	return a.feedOf(sym)
}

// rth is whether the chart shows a CME future's regular trading hours only:
// the setting is on, and the bars are shorter than a day.
func (a *application) rth() bool {
	return strings.HasPrefix(a.symbol, "CME:") && a.set.FuturesRTH && a.intervalMs() < 86_400_000
}

// byFeed splits names by where they come from, keeping their order: each
// exchange's pairs and perpetuals, then Yahoo's, then Eastmoney's.
func byFeed(names []string) (groups [][]string) {
	source := func(n string) string {
		switch {
		case market.IsYahoo(n):
			return "yahoo"
		case market.IsEastmoney(n):
			return "east"
		case market.IsCnFuture(n):
			return "cnfuture"
		case market.IsOanda(n):
			return "oanda"
		case market.IsBiquote(n):
			return "biquote"
		}
		ex, _ := market.ExchangeOf(n)
		if market.IsPerp(n) {
			return ex.Name + ".P"
		}
		return ex.Name
	}
	by := map[string][]string{}
	for _, n := range names {
		by[source(n)] = append(by[source(n)], n)
	}
	var order []string
	for _, ex := range market.Exchanges {
		order = append(order, ex.Name, ex.Name+".P")
	}
	for _, s := range append(order, "yahoo", "east", "cnfuture", "oanda", "biquote") {
		if g := by[s]; len(g) > 0 {
			groups = append(groups, g)
		}
	}
	return groups
}

// lookup fetches names and price steps. One delisted name fails a batch, so
// then it asks one by one. The UI thread alone keeps a.infos and its copy on
// disk, so lookups running at once never write the file over each other.
func (a *application) lookup(ctx context.Context, names []string) {
	var syms []market.Symbol
	for _, group := range byFeed(names) {
		feed := a.feedOf(group[0])
		got, err := feed.Symbols(ctx, group...)
		if err != nil && len(group) > 1 {
			for _, n := range group {
				if s, err := feed.Symbols(ctx, n); err == nil {
					got = append(got, s...)
				}
			}
		}
		syms = append(syms, got...)
	}
	if len(syms) == 0 {
		return
	}
	a.post(func() {
		defer a.publishUI()
		for _, s := range syms {
			a.infos[s.Name] = s
		}
		a.searchGen++
		a.refreshWatch()
		a.writeSymbolCache(a.marketCacheFile("symbol-info.json"), a.infos)
	})
}

// loadPerps fetches every perpetual once, for the search, the last
// session's list searchable until it comes. It takes a proxy from mainland
// China; without one the search has no perpetuals' prices.
func (a *application) loadPerps() {
	if a.perpState == 1 || a.perpState == 2 {
		return
	}
	a.perpState = 1
	file := a.marketCacheFile("search-perps.json")
	if cached, ok := a.readTickerCache(file); ok {
		a.perps = cached
		a.searchGen++
	}
	a.spawn(func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		all, err := a.perpFetch(ctx)
		a.post(func() {
			defer a.publishUI()
			if err != nil {
				a.perpState = 3
				return
			}
			a.perps, a.perpState = all, 2
			a.searchGen++
			a.writeTickerCache(file, all)
		})
	})
}

// fetchOtherTickers is the default feed for the exchanges after Binance.
// Each list comes on its own; a venue that is down is simply left out.
func fetchOtherTickers(ctx context.Context, h *http.Client) ([]market.Ticker, error) {
	feeds := make([]market.Crypto, 0, 2*(len(market.Exchanges)-1))
	for _, ex := range market.Exchanges[1:] {
		if ex.Spot != nil {
			feeds = append(feeds, ex.Spot(h))
		}
		feeds = append(feeds, ex.Perp(h))
	}
	got, errs := make([][]market.Ticker, len(feeds)), make([]error, len(feeds))
	var wg sync.WaitGroup
	for i, feed := range feeds {
		wg.Add(1)
		go func(i int, f market.Crypto) {
			defer wg.Done()
			got[i], errs[i] = f.Tickers(ctx)
		}(i, feed)
	}
	wg.Wait()
	var out []market.Ticker
	seen := make(map[string]bool)
	for i := range feeds {
		if errs[i] == nil {
			for _, t := range got[i] {
				// Hyperliquid's feed serves both names of its perpetual;
				// keep one copy of a symbol in the search list.
				if seen[t.Symbol] {
					continue
				}
				seen[t.Symbol] = true
				out = append(out, t)
			}
		}
	}
	if len(out) == 0 {
		return nil, errors.New("no exchange lists")
	}
	return out, nil
}

// loadExchanges fetches every market of the exchanges after Binance once,
// for the search, the last session's list searchable until it comes.
// Binance's are loadAll's and loadPerps'. Without a proxy the other venues
// may not answer.
func (a *application) loadExchanges() {
	file := a.marketCacheFile("search-others.json")
	if cached, ok := a.readTickerCache(file); ok {
		a.others = cached
		a.searchGen++
	}
	a.spawn(func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		all, err := a.othersFetch(ctx)
		a.post(func() {
			defer a.publishUI()
			if err != nil {
				return // the old list stays, without prices, until the venues answer
			}
			a.others = all
			a.searchGen++
			a.writeTickerCache(file, all)
		})
	})
}

// loadAll fetches every Binance market once, for the search, the last
// session's list searchable until it comes.
func (a *application) loadAll() {
	if a.allState == 1 || a.allState == 2 {
		return
	}
	a.allState = 1
	file := a.marketCacheFile("search-all.json")
	if cached, ok := a.readTickerCache(file); ok {
		a.all = cached
		a.searchGen++
	}
	a.spawn(func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		all, err := a.allFetch(ctx)
		a.post(func() {
			defer a.publishUI()
			if err != nil {
				a.allState = 3
				return
			}
			a.all, a.allState = all, 2
			a.searchGen++
			a.writeTickerCache(file, all)
		})
	})
}

// syncClock measures Binance's clock against ours, for the bar countdown.
func (a *application) syncClock() {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	t0 := time.Now()
	server, err := a.bin.ServerTime(ctx)
	if err != nil {
		return
	}
	off := server - t0.Add(time.Since(t0)/2).UnixMilli()
	a.post(func() { a.clock = off })
}

// watch keeps sym on the watchlist shown, new at the top of its market's
// section, or in a list of the user's own of its first, and opens the
// section it is in, to show where it went.
func (a *application) watch(sym string) {
	sec := sectionOf(sym)
	d := a.deck()
	if d != nil {
		if len(d.Groups) == 0 {
			d.Groups = []watchGroup{{Name: lang.T("自选")}}
		}
		sec = d.Groups[0].Name
		for _, g := range d.Groups {
			if slices.Contains(g.Symbols, sym) {
				sec = g.Name
				break
			}
		}
	}
	if f := a.foldedList(); slices.Contains(*f, sec) {
		*f = slices.DeleteFunc(slices.Clone(*f), func(s string) bool { return s == sec })
		a.save()
	}
	if a.watched(sym) {
		return
	}
	if d != nil {
		groups := cloneGroups(d.Groups)
		groups[0].Symbols = slices.Insert(groups[0].Symbols, 0, sym)
		d.Groups = groups
	} else {
		a.set.Watch = slices.Insert(slices.Clone(a.set.Watch), 0, sym)
	}
	a.save()
	a.watchQuotes()
}

// unwatch takes sym off the watchlist shown, from every section of it.
func (a *application) unwatch(sym string) {
	drop := func(s string) bool { return s == sym }
	if d := a.deck(); d != nil {
		groups := cloneGroups(d.Groups)
		for i := range groups {
			groups[i].Symbols = slices.DeleteFunc(groups[i].Symbols, drop)
		}
		d.Groups = groups
	} else {
		a.set.Watch = slices.DeleteFunc(slices.Clone(a.set.Watch), drop)
	}
	a.save()
	a.watchQuotes()
}

// openSymSearch opens the symbol search over the charts, typed seed in it.
func (a *application) openSymSearch(seed string) {
	defer a.publishUI()
	if a.symSearch {
		return
	}
	a.clearSearch()
	a.setSearchQuery(seed)
	a.symSearch, a.symSearchCompare = true, false
	a.qb.seed, a.qb.seeded = seed, time.Now()
}

// choose shows sym on the chart from the symbol search, which closes,
// leaving the watchlist as it is. In compare mode it overlays sym instead.
func (a *application) choose(sym string) {
	defer a.publishUI()
	compare := a.symSearchCompare
	tab := a.symTab
	a.symSearch, a.symSearchCompare, a.symTab = false, false, -1
	a.clearSearch()
	if compare {
		a.addCompare(sym)
		return
	}
	if ts := a.pendTab; ts != nil { // the new tab the search was asked for, made now
		a.pendTab = nil
		a.addTab(*ts)
		if sym != a.symbol {
			a.openSynced(sym, a.interval)
		}
		a.watchQuotes()
		return
	}
	if tab >= 0 && tab < len(a.tabs) {
		a.showTab(tab)
	}
	if sym != a.symbol {
		a.openSynced(sym, a.interval)
	}
	if tab >= 0 { // the tab's new market is followed, as tabSymbols says
		a.watchQuotes()
	}
}

// names splits a market's name into what it trades and what it is priced in,
// guessing from common quote assets until Binance says. A future or a stock
// is its code, priced in dollars: "NQ", "AAPL".
func (a *application) names(sym string) (base, quote string) {
	if s, ok := a.infos[sym]; ok && s.Base != "" {
		return s.Base, s.Quote
	}
	if in, ok := market.InstrumentOf(sym); ok {
		return in.Code, ""
	}
	return splitPair(market.Code(sym)) // a perpetual: as its pair
}

// priceDecimals is how many decimals sym's prices show; sample stands in until
// its step is known.
func (a *application) priceDecimals(sym string, sample float64) int {
	if tick := a.tick(sym); tick > 0 {
		return decimals(tick)
	}
	return autoDecimals(sample)
}

// home is where the newest bar rests: as many bars from the right edge as
// the settings leave room for.
func (a *application) home() float32 { return float32(a.set.Chart.RightBars) }

// clampView is clamp for the chart's view v in a plot w wide, its edges
// locked when the settings say.
func (a *application) clampView(v *view, w float32, n int) {
	v.clamp(w, n, a.widest())
	if a.set.Chart.LockEdges && n > 0 && w > 0 {
		v.lock(w, n, a.home(), a.atStart)
	}
}

// chartDecimals is how many decimals the chart's prices show: as the settings
// say, else the market's step.
func (a *application) chartDecimals(sample float64) int {
	if d := a.set.Chart.Precision; d >= 0 {
		return d
	}
	return a.priceDecimals(a.symbol, sample)
}

// tick is sym's price step, 0 until known. A future's is known at once.
func (a *application) tick(sym string) float64 {
	if s, ok := a.infos[sym]; ok && s.Tick > 0 {
		return s.Tick
	}
	if i, ok := a.oandaByID[sym]; ok && a.oandaList[i].Tick > 0 {
		return a.oandaList[i].Tick
	}
	if i, ok := a.bqByID[sym]; ok && a.bqList[i].Tick > 0 {
		return a.bqList[i].Tick // the search knows its markets' steps before they are opened
	}
	in, _ := market.InstrumentOf(sym)
	return in.Tick
}

// after is what reads, muted, after a market's name: "/USDT" for a pair,
// what it is for a future or a stock: " 纳指 E-mini", " Apple Inc.". In
// English a US stock goes by its own name, not the Chinese one.
func (a *application) after(sym string) string {
	_, quote := a.names(sym)
	if market.IsPerp(sym) {
		return suffix(quote) + " " + a.perpKind(sym)
	}
	if market.IsOanda(sym) { // what it is, as OANDA names it: "Gold/USD"
		if s, ok := a.infos[sym]; ok && s.Desc != "" {
			return " " + lang.T(s.Desc)
		}
		if i, ok := a.oandaByID[sym]; ok && a.oandaList[i].Name != "" {
			return " " + lang.T(a.oandaList[i].Name)
		}
		return ""
	}
	if !market.IsListed(sym) {
		return suffix(quote)
	}
	in := popularByID[sym]
	for _, d := range []*stockDir{&a.us, &a.nse} {
		if i, ok := d.byID[sym]; ok {
			in = d.list[i]
		}
	}
	if zh, _, _ := strings.Cut(in.Alias, " "); zh != "" && !lang.English() { // 英伟达, as the futures read in Chinese
		return " " + zh
	}
	if zh := a.zhNames[sym]; zh != "" && !lang.English() { // 闪迪, as Eastmoney calls it
		return " " + zh
	}
	if s, ok := a.infos[sym]; ok && s.Desc != "" {
		return " " + lang.T(s.Desc)
	}
	if in.Name != "" {
		return " " + lang.T(in.Name)
	}
	if n := a.usNames[sym]; n != "" {
		return " " + n
	}
	if in, _ := market.InstrumentOf(sym); in.Name != "" {
		return " " + lang.T(in.Name)
	}
	return ""
}

// countsDown is whether the newest bar's close is a bar's length after it
// opened, for the countdown: not for a stock's or a future's day, which
// closes with its session.
func (a *application) countsDown(ivMs int64) bool {
	return !market.IsListed(a.symbol) || ivMs < 86_400_000
}

// delay is how late the market on the chart comes.
func (a *application) delay() time.Duration {
	in, _ := market.InstrumentOf(a.symbol)
	return in.Delay
}

// dayOf is when the day holding a time began, for the day lines: a stock's
// or a future's session (9:30 or 18:00 the evening before, New York time),
// a metal's quoted by OANDA or biquote (18:00 in New York too), a pair's
// midnight as the settings say.
func (a *application) dayOf() func(int64) int64 {
	if a.interval == intradayKey {
		return a.intradayDayOf() // 分时's day is the one its bars are of
	}
	if in, ok := daySession(a.symbol); ok {
		return in.SessionStart
	}
	return midnights(a.set.Chart.breakLoc())
}

// daySession is the market's session, for the day lines and 分时: the
// exchanges OpenBar knows, and the metals, index CFDs and pairs OANDA and
// biquote quote.
func daySession(sym string) (market.Instrument, bool) {
	if in, ok := market.InstrumentOf(sym); ok {
		return in, true
	}
	return market.SpotSession(sym)
}

// perpKind is what a perpetual is: 永续, or for one on a stock or gold,
// 股票永续 or 商品永续.
func (a *application) perpKind(sym string) string {
	if s := a.infos[sym]; s.Desc != "" {
		return lang.T(s.Desc)
	}
	return lang.T("永续")
}

// venue is where sym trades, and how late its prices are, for the legend:
// 上交所, 港交所, Cboe · 晚 15 分钟.
func venue(sym string) string {
	if market.IsOanda(sym) {
		return "Oanda"
	}
	if market.IsBiquote(sym) {
		return "Biquote"
	}
	in, ok := market.InstrumentOf(sym)
	where := lang.T(cmp.Or(in.Venue, "美股"))
	ex, _ := market.ExchangeOf(sym)
	switch {
	case !ok && market.IsPerp(sym) && ex.Prefix != "":
		return lang.F("%s 永续", ex.Name)
	case !ok && market.IsPerp(sym):
		return lang.T("币安永续")
	case !ok:
		return ex.Name
	case in.Future && strings.HasPrefix(sym, "CME:"):
		where = "CME"
	case in.Future && in.Venue != "":
		where = lang.T(in.Venue)
	}
	if in.Delay > 0 {
		return lang.F("%s · 晚 %d 分钟", where, int(in.Delay.Minutes()))
	}
	return where
}

// exchangeTag is the exchange a coin's market is on, after its name in its
// row and the top bar, when it is not Binance's, which one without a tag
// is: "Bybit".
func exchangeTag(sym string) string {
	if market.IsOanda(sym) {
		return "Oanda"
	}
	if market.IsBiquote(sym) {
		return "Biquote"
	}
	if ex, ok := market.ExchangeOf(sym); ok && ex.Prefix != "" {
		return ex.Name
	}
	return ""
}

// lateWhat is what comes late, for the top bar's word on it.
func lateWhat(sym string) string {
	in, _ := market.InstrumentOf(sym)
	switch {
	case in.Future:
		return lang.T("CME 期货")
	case in.Index:
		return lang.F("%s 指数", lang.T(in.Venue))
	}
	return lang.F("%s股票", lang.T(in.Venue))
}

// hasVolume is whether sym's bars count what traded: a currency pair's, from
// Yahoo, are all 0.
func hasVolume(sym string) bool {
	in, _ := market.InstrumentOf(sym)
	return !in.FX
}

// volumeUnit is what a bar's volume counts: coins, contracts or shares.
func (a *application) volumeUnit(sym string) string {
	base, _ := a.names(sym)
	if in, ok := market.InstrumentOf(sym); ok {
		switch {
		case in.Future:
			return lang.T("手")
		case in.Index:
			return ""
		}
		return lang.T("股")
	}
	return base
}

func (a *application) intervalMs() int64 {
	iv, _ := intervalOf(a.interval)
	return iv.ms
}

// errText is what a feed's error says, for people: Eastmoney's resting and
// an exchange's throttle in the language shown, the rest as the source put
// it.
func errText(err error) string {
	for _, known := range []error{market.ErrEastmoneyResting, market.ErrThrottled, market.ErrTqLogin, market.ErrTqRefused} {
		if errors.Is(err, known) {
			return lang.T(known.Error())
		}
	}
	return err.Error()
}

func shorten(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n]) + "…"
	}
	return s
}
