package main

import (
	"cmp"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"

	mygostyle "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"candle/lang"
	"candle/market"
)

// The watchlist goes by market: coins, futures and US stocks each under a
// heading of their own, in the order the headings were dragged to. A click
// on a heading folds its section away or opens it; rows drag up and down
// within their section.

type watchSection struct{ key, label string }

// sections are the markets the watchlist parts, in their first order.
var sections = []watchSection{{"crypto", "加密货币"}, {"perp", "永续合约"}, {"futures", "期货"}, {"fx", "外汇"}, {"us", "美股"},
	{"cn", "A股"}, {"hk", "港股"}, {"kr", "韩股"}, {"jp", "日股"}, {"in", "印股"}, {"br", "巴西股"}, {"uk", "英股"}}

// indexSections are the sections of the indices named on TradingView's TVC:
// their markets'.
var indexSections = map[string]string{"TVC:NI225": "jp", "TVC:SPX": "us", "TVC:IXIC": "us", "TVC:DJI": "us", "TVC:DXY": "fx", "TVC:UKX": "uk"}

// venueSections are the data sources that are no asset class of their own: a
// market of theirs goes into a section of the source, which shows while one of
// its markets is watched.
var venueSections = []watchSection{{"oanda", "Oanda"}, {"bq", "Biquote"}}

// sectionOf is the section a market goes in.
func sectionOf(sym string) string {
	if sec, ok := indexSections[sym]; ok {
		return sec
	}
	switch {
	case strings.HasPrefix(sym, "CME:"), market.IsCnFuture(sym):
		return "futures"
	case strings.HasPrefix(sym, "FX:"):
		return "fx"
	case strings.HasPrefix(sym, "US:"), strings.HasPrefix(sym, "CBOE:"):
		return "us"
	case strings.HasPrefix(sym, "SSE:"), strings.HasPrefix(sym, "SZSE:"):
		return "cn"
	case strings.HasPrefix(sym, "HKEX:"):
		return "hk"
	case strings.HasPrefix(sym, "KRX:"):
		return "kr"
	case strings.HasPrefix(sym, "TSE:"):
		return "jp"
	case strings.HasPrefix(sym, "NSE:"), strings.HasPrefix(sym, "BSE:"):
		return "in"
	case strings.HasPrefix(sym, "BMFBOVESPA:"):
		return "br"
	case market.IsOanda(sym):
		return "oanda"
	case market.IsBiquote(sym):
		return "bq"
	case market.IsPerp(sym):
		return "perp"
	}
	return "crypto"
}

// sectionOrder is the sections in the order the settings keep. One they do
// not name (one added since: the perpetuals) goes after the one it follows
// at first, the perpetuals after the coins.
func (a *application) sectionOrder() []watchSection {
	all := slices.Clone(sections)
	for _, s := range venueSections {
		if slices.ContainsFunc(a.set.Watch, func(w string) bool { return sectionOf(w) == s.key }) {
			all = append(all, s)
		}
	}
	var out []watchSection
	for _, k := range a.set.Sections {
		i := slices.IndexFunc(all, func(s watchSection) bool { return s.key == k })
		if i >= 0 && !slices.Contains(out, all[i]) {
			out = append(out, all[i])
		}
	}
	for i, s := range all {
		if slices.Contains(out, s) {
			continue
		}
		at := 0
		if i > 0 {
			at = slices.Index(out, all[i-1]) + 1
		}
		out = slices.Insert(out, at, s)
	}
	return out
}

// A watchDeck is a watchlist of the user's own, as TradingView's lists:
// sections named as they like, any market in any of them, in the order
// dragged. Folded are the sections folded away, by name.
type watchDeck struct {
	Name   string
	Groups []watchGroup `json:",omitempty"`
	Folded []string     `json:",omitempty"`
}

type watchGroup struct {
	Name    string
	Symbols []string `json:",omitempty"`
}

func cloneGroups(gs []watchGroup) []watchGroup {
	out := slices.Clone(gs)
	for i := range out {
		out[i].Symbols = slices.Clone(out[i].Symbols)
	}
	return out
}

// deck is the user's own watchlist shown, nil for the one by market.
func (a *application) deck() *watchDeck {
	i := slices.IndexFunc(a.set.WatchDecks, func(d watchDeck) bool { return d.Name == a.set.ActiveDeck })
	if a.set.ActiveDeck == "" || i < 0 {
		return nil
	}
	return &a.set.WatchDecks[i]
}

// watchedSymbols are the markets of the watchlist shown, each once: those
// whose quotes and day's opens come.
func (a *application) watchedSymbols() []string {
	d := a.deck()
	if d == nil {
		return slices.Clone(a.set.Watch)
	}
	var out []string
	for _, g := range d.Groups {
		for _, s := range g.Symbols {
			if !slices.Contains(out, s) {
				out = append(out, s)
			}
		}
	}
	return out
}

func (a *application) watched(sym string) bool { return slices.Contains(a.watchedSymbols(), sym) }

func (a *application) toggleWatchCurrent() {
	defer a.publishUI()
	base, _ := a.names(a.symbol)
	if a.watched(a.symbol) {
		a.unwatch(a.symbol)
		a.notify(lang.F("已把 %s 移出自选", base), "")
	} else {
		a.watch(a.symbol)
		a.notify(lang.F("已把 %s 加入自选", base), "")
	}
}

// foldedList is where the watchlist shown keeps its sections folded away.
func (a *application) foldedList() *[]string {
	if d := a.deck(); d != nil {
		return &d.Folded
	}
	return &a.set.Folded
}

// A flagColor is a flag a market on the watchlist can wear, as
// TradingView's: a click on a row's left edge puts the red one on.
type flagColor struct {
	key, label string
	color      mygostyle.Color
}

var flagColors = []flagColor{
	{"red", "红旗", mygostyle.Hex("#f23645")}, {"blue", "蓝旗", mygostyle.Hex("#2962ff")}, {"green", "绿旗", mygostyle.Hex("#089981")},
	{"orange", "橙旗", mygostyle.Hex("#ff9800")}, {"purple", "紫旗", mygostyle.Hex("#9c27b0")},
}

func flagColorOf(key string) (flagColor, bool) {
	i := slices.IndexFunc(flagColors, func(f flagColor) bool { return f.key == key })
	if i < 0 {
		return flagColor{}, false
	}
	return flagColors[i], true
}

// setFlag puts the flag key on sym, "" taking it off.
func (a *application) setFlag(sym, key string) {
	flags := maps.Clone(a.set.Flags)
	if flags == nil {
		flags = map[string]string{}
	}
	if key == "" {
		delete(flags, sym)
	} else {
		flags[sym] = key
	}
	if len(flags) == 0 {
		flags = nil
	}
	a.set.Flags = flags
	a.save()
}

// flagShown is whether sym shows with the flag filter as chosen: "" all,
// "any" those with a flag, else those with that one.
func (a *application) flagShown(sym string) bool {
	switch f := a.set.Flags[sym]; a.set.FlagFilter {
	case "":
		return true
	case "any":
		return f != ""
	default:
		return f == a.set.FlagFilter
	}
}

// A watchRow is a row of the watchlist: a section's heading, with the number
// of its markets, or a market.
type watchRow struct {
	sec watchSection
	sym string // "" for the heading
	n   int
}

// watchRows are the watchlist's rows: each section with markets, its heading
// and, unless folded, its markets in the order of the watchlist, those the
// flag filter passes. A section of the user's own shows empty too, to drop
// markets in, unless the filter is on.
func (a *application) watchRows() []watchRow {
	var rows []watchRow
	folded := *a.foldedList()
	add := func(s watchSection, syms []string, keepEmpty bool) {
		syms = slices.DeleteFunc(syms, func(w string) bool { return !a.flagShown(w) })
		if len(syms) == 0 && (!keepEmpty || a.set.FlagFilter != "") {
			return
		}
		a.sortWatch(syms)
		rows = append(rows, watchRow{sec: s, n: len(syms)})
		if slices.Contains(folded, s.key) {
			return
		}
		for _, w := range syms {
			rows = append(rows, watchRow{sec: s, sym: w})
		}
	}
	if d := a.deck(); d != nil {
		for _, g := range d.Groups {
			add(watchSection{g.Name, g.Name}, slices.Clone(g.Symbols), true)
		}
		return rows
	}
	for _, s := range a.sectionOrder() {
		var syms []string
		for _, w := range a.set.Watch {
			if sectionOf(w) == s.key {
				syms = append(syms, w)
			}
		}
		add(s, syms, false)
	}
	return rows
}

// sortWatch sorts a section's markets as a click on a column's name chose,
// those without the number last either way; unsorted, they stay as dragged.
func (a *application) sortWatch(syms []string) {
	s := a.set.WatchSort
	if s.Col == "" {
		return
	}
	value := func(sym string) (float64, bool) {
		q, ok := a.quotes[sym]
		if !ok {
			return 0, false
		}
		chg, moved := a.change(sym, q)
		switch s.Col {
		case "last":
			return q.Last, true
		case "chg":
			return q.Last - q.Last/(1+chg), moved
		case "vol":
			return q.QuoteVolume, q.QuoteVolume > 0
		}
		return chg, moved
	}
	slices.SortStableFunc(syms, func(x, y string) int {
		var r int
		if s.Col == "sym" {
			bx, _ := a.names(x)
			by, _ := a.names(y)
			r = strings.Compare(bx, by)
		} else {
			vx, okx := value(x)
			vy, oky := value(y)
			if okx != oky { // the unknown last, whichever way
				if okx {
					return -1
				}
				return 1
			}
			r = cmp.Compare(vx, vy)
		}
		if s.Desc {
			return -r
		}
		return r
	})
}

// moveWatch moves the market of row from to before row to (len(rows) for
// the end), keeping it in its section: dropped above it, it goes to the top,
// below it to the bottom. The other sections' markets stay as they are. In
// a list of the user's own it goes into the section it drops in.
func (a *application) moveWatch(rows []watchRow, from, to int) {
	if d := a.deck(); d != nil {
		to = min(to, len(rows))
		a.moveTo(rows[from].sym, rows[max(to-1, 0)].sec.key, rows[:to])
		return
	}
	sym, key := rows[from].sym, rows[from].sec.key
	at := 0 // the section's other markets above where it drops
	for _, r := range rows[:min(to, len(rows))] {
		if r.sec.key == key && r.sym != "" && r.sym != sym {
			at++
		}
	}
	var mine []string
	for _, w := range a.set.Watch {
		if sectionOf(w) == key && w != sym {
			mine = append(mine, w)
		}
	}
	mine = slices.Insert(mine, at, sym)
	watch, j := slices.Clone(a.set.Watch), 0
	for i, w := range watch {
		if sectionOf(w) == key {
			watch[i], j = mine[j], j+1
		}
	}
	a.set.Watch = watch
	a.save()
}

// moveTo moves sym, in the user's own list, into its section group, after
// the section's markets among above (all of them for nil).
func (a *application) moveTo(sym, group string, above []watchRow) {
	d := a.deck()
	groups := cloneGroups(d.Groups)
	g := slices.IndexFunc(groups, func(g watchGroup) bool { return g.Name == group })
	if g < 0 {
		return
	}
	at := 0
	for _, r := range above {
		if r.sec.key == group && r.sym != "" && r.sym != sym {
			at++
		}
	}
	if above == nil {
		at = len(groups[g].Symbols)
	}
	for i := range groups {
		groups[i].Symbols = slices.DeleteFunc(groups[i].Symbols, func(s string) bool { return s == sym })
	}
	groups[g].Symbols = slices.Insert(groups[g].Symbols, min(at, len(groups[g].Symbols)), sym)
	d.Groups = groups
	a.save()
}

// moveSection puts the section key where the section to is: after it,
// dragged from above, before it from below.
func (a *application) moveSection(key, to string) {
	if d := a.deck(); d != nil {
		name := func(n string) func(watchGroup) bool { return func(g watchGroup) bool { return g.Name == n } }
		from, at := slices.IndexFunc(d.Groups, name(key)), slices.IndexFunc(d.Groups, name(to))
		if from < 0 || at < 0 || from == at {
			return
		}
		g := d.Groups[from]
		d.Groups = slices.Insert(slices.Delete(cloneGroups(d.Groups), from, from+1), at, g)
		a.save()
		return
	}
	var order []string
	for _, s := range a.sectionOrder() {
		order = append(order, s.key)
	}
	from, at := slices.Index(order, key), slices.Index(order, to)
	if from < 0 || at < 0 || from == at {
		return
	}
	order = slices.Insert(slices.Delete(order, from, from+1), at, key)
	a.set.Sections = order
	a.save()
}

// fold folds the section key away, or opens it.
func (a *application) fold(key string) {
	f := a.foldedList()
	if i := slices.Index(*f, key); i >= 0 {
		*f = slices.Delete(slices.Clone(*f), i, i+1)
	} else {
		*f = append(slices.Clone(*f), key)
	}
	a.save()
}

// showDeck shows the user's list name, "" for the one by market.
func (a *application) showDeck(name string) {
	a.set.ActiveDeck = name
	a.save()
	a.watchQuotes()
}

// uniqueName is name, or with a number after it when names has it.
func uniqueName(name string, names []string) string {
	out := name
	for i := 2; slices.Contains(names, out); i++ {
		out = fmt.Sprintf("%s %d", name, i)
	}
	return out
}

func (a *application) deckNames() (out []string) {
	for _, d := range a.set.WatchDecks {
		out = append(out, d.Name)
	}
	return out
}

func (a *application) groupNames() (out []string) {
	for _, g := range a.deck().Groups {
		out = append(out, g.Name)
	}
	return out
}

// addDeck keeps a list named name, with groups, and shows it.
func (a *application) addDeck(name string, groups []watchGroup, folded []string) {
	name = uniqueName(name, a.deckNames())
	a.set.WatchDecks = append(slices.Clone(a.set.WatchDecks), watchDeck{Name: name, Groups: groups, Folded: folded})
	a.showDeck(name)
}

// copyDeck keeps the list shown as a list of the user's own, its sections
// named as they read, for regrouping and renaming.
func (a *application) copyDeck() {
	if d := a.deck(); d != nil {
		a.addDeck(d.Name, cloneGroups(d.Groups), slices.Clone(d.Folded))
		return
	}
	var groups []watchGroup
	var folded []string
	for _, s := range a.sectionOrder() {
		var syms []string
		for _, w := range a.set.Watch {
			if sectionOf(w) == s.key {
				syms = append(syms, w)
			}
		}
		if len(syms) == 0 {
			continue
		}
		name := lang.T(s.label)
		groups = append(groups, watchGroup{Name: name, Symbols: syms})
		if slices.Contains(a.set.Folded, s.key) {
			folded = append(folded, name)
		}
	}
	a.addDeck(lang.T("我的自选"), groups, folded)
}

func (a *application) deleteDeck(name string) {
	a.set.WatchDecks = slices.DeleteFunc(slices.Clone(a.set.WatchDecks), func(d watchDeck) bool { return d.Name == name })
	if a.set.ActiveDeck == name {
		a.set.ActiveDeck = ""
	}
	a.save()
	a.watchQuotes()
}

// deleteGroup takes the section name out of the list shown, its markets
// going to the section above it, or below it for the first.
func (a *application) deleteGroup(name string) {
	d := a.deck()
	i := slices.IndexFunc(d.Groups, func(g watchGroup) bool { return g.Name == name })
	if i < 0 || len(d.Groups) < 2 {
		return
	}
	groups := cloneGroups(d.Groups)
	to := max(i-1, 0)
	if i == 0 {
		to = 1
	}
	for _, s := range groups[i].Symbols {
		if !slices.Contains(groups[to].Symbols, s) {
			groups[to].Symbols = append(groups[to].Symbols, s)
		}
	}
	d.Groups = slices.Delete(groups, i, i+1)
	d.Folded = slices.DeleteFunc(slices.Clone(d.Folded), func(f string) bool { return f == name })
	a.save()
}

// A naming is a name being typed in the bar over the watchlist: what for,
// a key of namings, and the name it replaces.
type naming struct {
	what, old, text string
}

// namings are what a name is typed for, with the words asking for it.
var namings = map[string]string{
	"deck":         "新列表的名称",
	"deck-rename":  "列表的新名称",
	"group":        "新分区的名称",
	"group-rename": "分区的新名称",
}

func (a *application) startNaming(what, old string) {
	a.naming = naming{what: what, old: old, text: old}
	a.publishUI()
}

// commitName does what the name was typed for; an empty one does nothing.
// A name the list has already gets a number after it.
func (a *application) commitName() {
	n := a.naming
	a.naming = naming{}
	defer a.publishUI()
	name := strings.TrimSpace(n.text)
	if name == "" || name == n.old {
		return
	}
	d := a.deck()
	if n.what == "deck" {
		a.addDeck(name, []watchGroup{{Name: lang.T("自选")}}, nil)
		return
	}
	if d == nil {
		return
	}
	switch n.what {
	case "deck-rename":
		d.Name = uniqueName(name, a.deckNames())
		a.set.ActiveDeck = d.Name
	case "group":
		d.Groups = append(cloneGroups(d.Groups), watchGroup{Name: uniqueName(name, a.groupNames())})
	case "group-rename":
		i := slices.IndexFunc(d.Groups, func(g watchGroup) bool { return g.Name == n.old })
		if i < 0 {
			return
		}
		name = uniqueName(name, a.groupNames())
		d.Groups = cloneGroups(d.Groups)
		d.Groups[i].Name = name
		if j := slices.Index(d.Folded, n.old); j >= 0 {
			d.Folded = slices.Clone(d.Folded)
			d.Folded[j] = name
		}
	}
	a.save()
}

// stepWatch shows on the chart the market by rows down the watchlist as it
// shows, around from the bottom to the top: -1 for the one above.
func (a *application) stepWatch(by int) {
	var syms []string
	for _, r := range a.watchRows() {
		if r.sym != "" {
			syms = append(syms, r.sym)
		}
	}
	if len(syms) == 0 {
		return
	}
	i := slices.Index(syms, a.symbol)
	switch {
	case i < 0 && by > 0:
		i = 0
	case i < 0:
		i = len(syms) - 1
	default:
		i = (i + by + len(syms)) % len(syms)
	}
	a.reveal = syms[i]
	a.openSynced(syms[i], a.interval)
}

// sectionDrag is a section's heading being dragged to another place.
type sectionDrag struct{ key string }

var chevronIcon = svg("<path d='m6 3.5 4.5 4.5-4.5 4.5'/>")

// watchlistRows shows the watchlist in its sections, the markets of each
// in cols columns, a heading across them; in one column a market is
// dragged to another place in its section.
func (a *application) watchlistRows(t *ui.Theme, k palette, cols int, nums []shownCol) {
	if a.watchRevision == nil {
		a.watchRevision = ui.NewSignal(0)
	}
	rows := ui.NewMemoFunc(func() []watchRow {
		a.watchRevision.Get()
		return a.watchRows()
	}, slices.Equal[[]watchRow])
	key := func(r watchRow) string { return r.sec.key + "|" + r.sym }
	row := func(r watchRow) {
		if r.sym == "" {
			a.sectionHeading(t, k, r)
		} else {
			name := modelValue(a, func() [2]string {
				base, _ := a.names(r.sym)
				return [2]string{base, a.after(r.sym)}
			})
			ui.DynamicOn(name.Get, func([2]string) { a.quoteRow(t, k, r.sym, nums) })
		}
	}
	unwatch := func(e ui.Element) {
		e.TabStop(false)
		for _, key := range []ui.Key{ui.KeyDelete, ui.KeyBackspace} {
			e.OnShortcut(0, key, func() {
				if a.watched(a.symbol) {
					a.unwatch(a.symbol)
				}
			})
		}
	}
	ui.Show(func() bool { return len(rows.Get()) > 0 }, func() {
		if cols > 1 {
			grid := ui.ScrollView().Key("watch-grid").Style(mygostyle.Grow(1), mygostyle.Width(mygostyle.Fill), mygostyle.MinHeight(0))
			unwatch(grid)
			grid.Children(func() {
				ui.Box().Style(mygostyle.Columns(mygostyle.Repeat(cols, mygostyle.Fr(1))), mygostyle.GapX(16), mygostyle.Width(mygostyle.Fill), mygostyle.Padding(0, 8, 8, 0)).Children(func() {
					ui.For(rows.Get, key, func(r watchRow) {
						if r.sym == "" {
							ui.Box().Key("watch-heading-" + r.sec.key).Style(mygostyle.ColumnSpan(-1)).Children(func() { row(r) })
						} else {
							row(r)
						}
					})
				})
			})
			return
		}
		ui.DynamicOn(func() bool { a.watchRevision.Get(); return a.set.WatchSort.Col == "" && a.set.FlagFilter == "" }, func(canMove bool) {
			list := ui.List(rows.Get, key, func(r watchRow, _ ui.ListRow) { row(r) }).Header(func(r watchRow) bool { return r.sym == "" })
			ui.Watch(func() string { a.watchRevision.Get(); return a.reveal }, func(sym, _ string) {
				if sym == "" {
					return
				}
				i := slices.IndexFunc(rows.Peek(), func(r watchRow) bool { return r.sym == sym })
				if i >= 0 {
					list.ScrollTo(i, 0)
				}
			})
			if canMove {
				list.Reorder(func(from []int, to int) {
					current := rows.Peek()
					if len(from) == 1 && from[0] >= 0 && from[0] < len(current) && current[from[0]].sym != "" {
						a.moveWatch(current, from[0], to)
					}
				})
			}
			unwatch(list.Key("watch").Style(mygostyle.Grow(1), mygostyle.Width(mygostyle.Fill), mygostyle.MinHeight(0)))
		})
	}, func() {
		ui.Text(func() string {
			a.watchRevision.Get()
			if a.set.FlagFilter != "" {
				return lang.T("没有带这种旗标的品种：右键一行，或点它左边，给它加上旗标")
			}
			return lang.T("在上面搜索币、期货或美股，点一下就会加进来")
		}).Style(mygostyle.FontSize(12), mygostyle.TextColor(t.TextMuted), mygostyle.Padding(12))
	})
}

// refreshWatch redraws the watchlist, which lights the chart shown's row
// whichever chart's feed or save asked.
func (a *application) refreshWatch() {
	if a.watchRevision != nil {
		a.on(a.activeCell(), func() { a.watchRevision.Update(func(v int) int { return v + 1 }) })
	}
}

// sectionHeading is a section's heading: its name and number of markets,
// folding it at a click and taking another heading dropped on it. It
// reports a click, and the section dropped on it.
func (a *application) sectionHeading(t *ui.Theme, k palette, r watchRow) {
	folded := func() bool { a.watchRevision.Get(); return slices.Contains(*a.foldedList(), r.sec.key) }

	h := ui.Row().Key("sec-"+r.sec.key).Style(mygostyle.Width(mygostyle.Fill), mygostyle.Height(30), mygostyle.NoShrink(true), mygostyle.Padding(0, 12, 0, 12), mygostyle.Gap(6), mygostyle.Align(mygostyle.Center), mygostyle.Background(k.bg), mygostyle.Cursor(mygostyle.CursorPointer)).Label(lang.T(r.sec.label)).Drag(sectionDrag{r.sec.key})
	over := ui.NewSignal(false)
	h.Style(mygostyle.Background(func() mygostyle.Color {
		if over.Get() {
			return k.chosen
		}
		return k.bg
	}), mygostyle.Dynamic(func() mygostyle.Attr {
		if over.Get() {
			return mygostyle.Hover(mygostyle.Background(k.chosen))
		}
		return mygostyle.Hover(mygostyle.Background(k.hover))
	}))
	h.OnDragOver(func(src sectionDrag, inside bool) { over.Set(inside && src.key != r.sec.key) })
	h.OnDrop(func(src sectionDrag, _ ui.Point) {
		if src.key != r.sec.key {
			a.moveSection(src.key, r.sec.key)
		}
	})
	h.OnClick(func() { a.fold(r.sec.key) })
	if d := a.deck(); d != nil { // the user's own section: renamed and deleted here
		name := r.sec.key
		h.ContextMenu(func(m *ui.Menu) {
			deck := a.deck()
			if deck == nil {
				return
			}
			m.Item(lang.T("重命名分区…")).OnClick(func() {
				a.startNaming("group-rename", name)
			})
			m.Item(lang.T("删除分区")).Tooltip(lang.T("它的品种归到上一个分区")).Disabled(len(deck.Groups) < 2).OnClick(func() {
				a.deleteGroup(name)
			})
		})
	}
	h.Tooltip(func() string {
		if folded() {
			return lang.T("点一下展开，拖动标题可以调换分区的顺序")
		}
		return lang.T("点一下收起，拖动标题可以调换分区的顺序")
	}).Children(func() {
		angle := func() float32 {
			if folded() {
				return 0
			}
			return 90
		}
		ui.Icon(chevronIcon).Style(mygostyle.Width(12), mygostyle.Height(12), mygostyle.NoShrink(true), mygostyle.TextColor(t.TextMuted), mygostyle.Rotate(angle))

		ui.Text(lang.T(r.sec.label)).Style(mygostyle.FontSize(12), mygostyle.FontWeight(600), mygostyle.TextColor(t.TextMuted), mygostyle.SingleLine(true))

		ui.Text(strconv.Itoa(r.n)).Style(mygostyle.FontSize(11), mygostyle.FontWeight(500), mygostyle.FontFeatures("tnum"), mygostyle.TextColor(k.muted), mygostyle.SingleLine(true), mygostyle.Padding(0, 6), mygostyle.Radius(9), mygostyle.Background(k.chip))
	})

}

var (
	// flagIcon is TradingView's flag on a row's left edge: a ribbon with a notch.
	flagIcon    = ui.MustParseSVG([]byte("<svg xmlns='http://www.w3.org/2000/svg' viewBox='0 0 10 14'><path d='M0 0h10L7 7l3 7H0z' fill='currentColor'/></svg>"))
	flagLine    = svg("<path d='M4 14V2.5M4 2.5h8l-2 3.25 2 3.25H4'/>")
	moreChevron = svg("<path d='m4.5 6 3.5 3.5L11.5 6'/>")
)

const watchBarH = 36

// watchBar heads the watchlist, as TradingView's: the list shown, switched
// in its menu, where lists of the user's own are made, copied, renamed and
// deleted; the flag filter; in a list of the user's own, a button that adds
// a section; the search, the columns and, on the right, the button folding
// the column away. Under it, a name being typed for one of those.
func (a *application) watchBar(t *ui.Theme, k palette) {
	deck := modelValue(a, func() string { return a.set.ActiveDeck })
	ui.Row().Key("watch-bar").Style(mygostyle.Width(mygostyle.Fill), mygostyle.Height(watchBarH), mygostyle.NoShrink(true), mygostyle.Padding(0, 8), mygostyle.Gap(2), mygostyle.Align(mygostyle.Center)).Children(func() {
		name := func() string {
			if d := deck.Get(); d != "" {
				return d
			}
			return lang.T("默认自选")
		}
		b := ui.ButtonBase().Key("deck-menu").Style(mygostyle.Height(28), mygostyle.MinWidth(0), mygostyle.Shrink(1), mygostyle.Padding(0, 8, 0, 8), mygostyle.Radius(4), mygostyle.Cursor(mygostyle.CursorPointer)).
			Label(lang.T("切换自选列表")).Tooltip(lang.T("切换自选列表，或新建自己分区的列表"))
		b.Style(mygostyle.Hover(mygostyle.Background(k.hover)))
		b.Children(func() {
			ui.Row().Style(mygostyle.Height(mygostyle.Fill), mygostyle.Gap(4), mygostyle.Align(mygostyle.Center)).Children(func() {
				ui.Text(name).Style(mygostyle.FontSize(15), mygostyle.FontWeight(600), mygostyle.TextColor(k.text), mygostyle.SingleLine(true), mygostyle.Shrink(1), mygostyle.MinWidth(0))
				ui.Icon(moreChevron).Style(mygostyle.Width(12), mygostyle.Height(12), mygostyle.NoShrink(true), mygostyle.TextColor(t.TextMuted))
			})
		})
		b.PopoverMenuButton(a.deckMenu)
		a.flagFilterButton(t, k)
		ui.Box().Style(mygostyle.Grow(1))
		ui.Show(func() bool { return deck.Get() != "" }, func() {
			legendButton(t, k, "add-group", "添加分区", plusIcon).OnClick(func() {
				a.startNaming("group", "")
			})
		})
		barButton := func(key, label, tip string, icon *ui.SVG) ui.Element {
			b := ui.ButtonBase().Key(key).Style(mygostyle.Width(28), mygostyle.Height(28), mygostyle.NoShrink(true), mygostyle.Align(mygostyle.Center), mygostyle.Justify(mygostyle.Center), mygostyle.Radius(6), mygostyle.Cursor(mygostyle.CursorPointer)).Label(label).Tooltip(tip)
			b.Group().Style(mygostyle.Hover(mygostyle.Background(k.hover)))
			return b.Children(func() {
				ui.Icon(icon).Style(mygostyle.Width(15), mygostyle.Height(15), mygostyle.TextColor(t.TextMuted), mygostyle.GroupHover(mygostyle.TextColor(t.Text)))
			})
		}
		barButton("watch-search", lang.T("打开品种搜索"), lang.T("搜索品种")+"  "+cmdKey+"K", searchIcon).OnClick(func() {
			a.openSymSearch("")
		})
		barButton("watch-columns", lang.T("自选列表的列"), lang.T("选择显示的列"), columnsIcon).Menu(a.watchColsMenu)
		if a.set.Chart.Watchlist == "" { // the band's sits on its top edge
			barButton("watch-fold", lang.T("折叠自选列表"), lang.T("折叠自选列表"), chevronIcon).OnClick(func() { a.foldWatch(true) })
		}
	})
	edit := modelValue(a, func() [2]string { return [2]string{a.naming.what, a.naming.old} })
	ui.DynamicOn(edit.Get, func(target [2]string) {
		if target[0] == "" {
			return
		}
		cancel := func() { a.naming = naming{}; a.publishUI() }
		ui.Row().Key("naming").Style(mygostyle.Width(mygostyle.Fill), mygostyle.NoShrink(true), mygostyle.Padding(4, 12, 2, 12), mygostyle.Gap(6), mygostyle.Align(mygostyle.Center)).Children(func() {
			ask := lang.T(namings[a.naming.what])

			textValue := ui.NewSignal(a.naming.text)
			in := ui.TextInput(textValue).OnChange(func() { a.naming.text = textValue.Peek() }).Placeholder(ask)
			in.Key("naming-"+a.naming.what).Style(mygostyle.Grow(1), mygostyle.MinWidth(0), mygostyle.Height(30), mygostyle.FontSize(13), mygostyle.Background(k.field)).Label(ask)
			in.AutoFocus()
			ui.Button(lang.T("确定")).OnClick(a.commitName)
			in.OnSubmit(a.commitName)
			ui.Button(lang.T("取消")).OnClick(cancel)
		})

		ui.Shortcut(0, ui.KeyEscape, cancel)
	})
}

// deckMenu switches the list shown and makes, copies, renames and deletes
// lists of the user's own.
func (a *application) deckMenu(m *ui.Menu) {
	m.Item(lang.T("默认自选")).Subtitle(lang.T("按市场自动分区")).Radio(a.deck() == nil).OnClick(func() {
		a.showDeck("")
	})
	for _, d := range a.set.WatchDecks {
		name := d.Name
		m.Item(name).Radio(a.set.ActiveDeck == name).OnClick(func() {
			a.showDeck(name)
		})
	}
	m.Separator()
	m.Item(lang.T("新建自定义列表…")).OnClick(func() {
		a.startNaming("deck", "")
	})
	m.Item(lang.T("复制当前为自定义列表")).Tooltip(lang.T("分区可以改名、增删，品种可以拖到任意分区")).OnClick(func() {
		a.copyDeck()
	})
	if d := a.deck(); d != nil {
		name := d.Name
		m.Separator()
		m.Item(lang.T("添加分区…")).OnClick(func() {
			a.startNaming("group", "")
		})
		m.Item(lang.T("重命名列表…")).OnClick(func() {
			a.startNaming("deck-rename", name)
		})
		m.Item(lang.F("删除列表「%s」", name)).Danger().OnClick(func() {
			a.deleteDeck(name)
		})
	}
}

// flagFilterButton shows the watchlist's markets with a flag only, or with
// one color of flag, as chosen in its menu.
func (a *application) flagFilterButton(t *ui.Theme, k palette) {
	filter := modelValue(a, func() string { return a.set.FlagFilter })
	col := func() mygostyle.Color {
		if f, ok := flagColorOf(filter.Get()); ok {
			return f.color
		}
		if filter.Get() == "any" {
			return k.text
		}
		return t.TextMuted
	}
	label := lang.T("按旗标筛选")
	b := ui.ButtonBase().Key("flag-filter").Style(mygostyle.Width(28), mygostyle.Height(28), mygostyle.NoShrink(true), mygostyle.Align(mygostyle.Center), mygostyle.Justify(mygostyle.Center), mygostyle.Radius(4), mygostyle.Cursor(mygostyle.CursorPointer)).Label(label).Tooltip(label)
	b.Style(mygostyle.Dynamic(func() mygostyle.Attr {
		if filter.Get() != "" {
			return mygostyle.Background(k.chosen)
		}
		return mygostyle.Hover(mygostyle.Background(k.hover))
	}))
	b.Children(func() {
		ui.Icon(flagLine).Style(mygostyle.Width(16), mygostyle.Height(16), mygostyle.TextColor(col))
	})
	b.PopoverMenuButton(func(m *ui.Menu) {
		pick := func(label, key string) {
			m.Item(lang.T(label)).Radio(a.set.FlagFilter == key).OnClick(func() {
				a.set.FlagFilter = key
				a.save()
			})
		}
		pick("显示全部", "")
		pick("所有带旗标的", "any")
		m.Separator()
		for _, f := range flagColors {
			pick(f.label, f.key)
		}
	})
}

// rowMenu is a watchlist row's right-click menu: its flag, the section it
// is in, in a list of the user's own, and taking it off.
func (a *application) rowMenu(m *ui.Menu, sym string) {
	now := a.set.Flags[sym]
	for _, f := range flagColors {
		key := f.key
		if now == key {
			key = ""
		}
		m.Item(lang.T(f.label)).Checked(now == f.key).OnClick(func() {
			a.setFlag(sym, key)
		})
	}
	m.Item(lang.T("清除旗标")).Disabled(now == "").OnClick(func() {
		a.setFlag(sym, "")
	})
	if d := a.deck(); d != nil && len(d.Groups) > 1 {
		m.Separator()
		m.Submenu(lang.T("移到分区"), func(m *ui.Menu) {
			for _, g := range d.Groups {
				name, in := g.Name, slices.Contains(g.Symbols, sym)
				m.Item(lang.T(name)).Checked(in).Disabled(in).OnClick(func() {
					a.moveTo(sym, name, nil)
				})
			}
		})
	}
	m.Separator()
	m.Item(lang.T("移出自选")).OnClick(func() {
		a.unwatch(sym)
	})
}

// watchDetail, under the watchlist, is the chart's market, as TradingView's:
// its name and where it trades, its last price and move, whether its prices
// come live, and what else came in about it. Its top edge drags it higher or
// lower; its button folds it to its first line, and opens it again.
func (a *application) watchDetail(t *ui.Theme, k palette) {
	type detailMarket struct {
		symbol, base, quote string
		expanded            bool
	}
	marketState := modelValue(a, func() detailMarket {
		base, quote := a.names(a.symbol)
		return detailMarket{a.symbol, base, quote, a.set.Chart.WatchDetail}
	})
	ui.DynamicOn(marketState.Get, func(m detailMarket) {
		c := ui.Current()
		st := &a.set.Chart
		room := func() float32 { return c.Size().Get().Height - topChrome - 48 - watchBarH - 26 - 120 }
		height := modelValue(a, func() float32 { return float32(st.WatchDetailH) })
		detailHeight := func() float32 {
			if !m.expanded {
				return 44
			}
			return min(height.Get(), room())
		}
		base, quote := m.base, m.quote
		ui.Column().Key("watch-detail").Style(mygostyle.Width(mygostyle.Fill), mygostyle.Height(detailHeight), mygostyle.Collapse(func() bool {
			least := float32(detailMinH)
			if !m.expanded {
				least = 44
			}
			return detailHeight() < least || room() < least
		}), mygostyle.NoShrink(true), mygostyle.BorderColor(k.line), mygostyle.Overflow(mygostyle.ClipY), mygostyle.BorderWidth(1, 0, 0, 0)).Children(func() {
			ui.Row().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Height(44), mygostyle.NoShrink(true), mygostyle.Padding(0, 8, 0, 14), mygostyle.Gap(10), mygostyle.Align(mygostyle.Center)).Children(func() {
				a.symIcon(a.symbol, 26)
				ui.RichText(func() {
					ui.Text(base).Style(mygostyle.FontSize(16), mygostyle.FontWeight(700), mygostyle.TextColor(k.text))
					ui.Text(suffix(quote)).Style(mygostyle.FontSize(13), mygostyle.TextColor(t.TextMuted))
				}).
					Style(mygostyle.SingleLine(true), mygostyle.Shrink(1), mygostyle.MinWidth(0))
				ui.Box().Style(mygostyle.Grow(1))
				label, angle := "收起商品详情", float32(90)
				if !m.expanded {
					label, angle = "展开商品详情", -90
				}
				b := ui.ButtonBase().Key("detail-fold").Style(mygostyle.Width(26), mygostyle.Height(26), mygostyle.NoShrink(true), mygostyle.Align(mygostyle.Center), mygostyle.Justify(mygostyle.Center), mygostyle.Radius(4), mygostyle.Cursor(mygostyle.CursorPointer)).
					Label(lang.T(label)).Tooltip(lang.T(label))
				b.Style(mygostyle.Hover(mygostyle.Background(k.hover)))
				b.Children(func() {
					ui.Icon(chevronIcon).Style(mygostyle.Width(12), mygostyle.Height(12), mygostyle.TextColor(t.TextMuted), mygostyle.Rotate(angle))
				}).OnClick(func() {
					st.WatchDetail = !st.WatchDetail
					a.save()
				})
			})
			if !m.expanded {
				return
			}
			// Below the name, what does not fit the height dragged scrolls.
			ui.ScrollView().Key("watch-detail-body").Style(mygostyle.Grow(1), mygostyle.Width(mygostyle.Fill), mygostyle.MinHeight(0)).Children(func() {
				type detail struct {
					desc, status string
					ink          mygostyle.Color
					last, from   float64
					ok, moved    bool
					stats        [4][2]string
					ext          market.ExtQuote
					extended     bool
				}
				read := func() detail {
					var d detail
					d.desc = a.describe(a.symbol)
					d.status, d.ink = a.streamState(t, k)
					d.last, d.from, _, d.ok, d.moved = a.lastPrice()
					copy(d.stats[:], a.detailStats(d.from, d.moved))
					d.ext, d.extended = a.extQuote(a.symbol)
					return d
				}
				data := modelValue(a, read)
				cell := modelValue(a, a.activeCell)
				ui.Watch(func() [2]uint64 {
					var revision uint64
					if rev := cell.Get().dataRevision; rev != nil {
						revision = rev.Get()
					}
					return [2]uint64{uint64(a.watchRevision.Get()), revision}
				}, func(_, _ [2]uint64) { data.Set(read()) })
				ui.Column().Style(mygostyle.Width(mygostyle.Fill)).Children(func() {
					ui.Text(func() string { return data.Get().desc }).Style(mygostyle.FontSize(12), mygostyle.TextColor(t.TextMuted), mygostyle.SingleLine(true), mygostyle.Width(mygostyle.Fill), mygostyle.Padding(0, 14))
					ui.Row().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Padding(6, 14, 0, 14), mygostyle.Gap(6), mygostyle.Align(mygostyle.End)).Children(func() {
						ui.Show(func() bool { return data.Get().ok }, func() {
							ui.Text(func() string { return a.commaPrice(m.symbol, data.Get().last) }).Style(mygostyle.FontSize(26), mygostyle.FontWeight(700), mygostyle.FontFeatures("tnum"), mygostyle.TextColor(k.text), mygostyle.SingleLine(true), mygostyle.NoShrink(true))
							if quote != "" {
								ui.Text(quote).Style(mygostyle.FontSize(12), mygostyle.TextColor(t.TextMuted), mygostyle.SingleLine(true), mygostyle.NoShrink(true), mygostyle.Margin(0, 0, 5, 0))
							}
							ui.Show(func() bool { d := data.Get(); return d.moved && d.from > 0 }, func() {
								change := func() float64 { d := data.Get(); return d.last/d.from - 1 }
								ui.Text(func() string {
									d := data.Get()
									return a.signedPrice(m.symbol, d.last-d.from) + fmt.Sprintf("  %+.2f%%", change()*100)
								}).Style(mygostyle.FontSize(13.5), mygostyle.FontWeight(600), mygostyle.FontFeatures("tnum"), mygostyle.TextColor(func() mygostyle.Color { return k.move(change()) }), mygostyle.SingleLine(true), mygostyle.NoShrink(true), mygostyle.Margin(0, 0, 4, 4))
							})
						}, func() {
							ui.Text("—").Style(mygostyle.FontSize(26), mygostyle.FontWeight(700), mygostyle.TextColor(t.TextMuted))
						})
					})
					ui.DynamicOn(func() market.ExtQuote {
						d := data.Get()
						if d.extended {
							return d.ext
						}
						return market.ExtQuote{}
					}, func(market.ExtQuote) { a.extDetail(t, k) })
					ink := func() mygostyle.Color { return data.Get().ink }
					ui.Row().Style(mygostyle.Padding(4, 14, 0, 14), mygostyle.Gap(6), mygostyle.Align(mygostyle.Center)).Children(func() {
						ui.Box().Style(mygostyle.Width(7), mygostyle.Height(7), mygostyle.Radius(3.5), mygostyle.Background(ink))
						ui.Text(func() string { return data.Get().status }).Style(mygostyle.FontSize(12), mygostyle.TextColor(ink), mygostyle.SingleLine(true))
					})
					ui.Show(func() bool { return data.Get().stats[0][0] != "" }, func() {
						ui.Box().Style(mygostyle.Columns(mygostyle.Repeat(2, mygostyle.Fr(1))), mygostyle.GapX(16), mygostyle.GapY(8), mygostyle.Width(mygostyle.Fill), mygostyle.Padding(12, 14, 12, 14)).Children(func() {
							for i := range data.Peek().stats {
								ui.Show(func() bool { return data.Get().stats[i][0] != "" }, func() {
									ui.Column().Style(mygostyle.MinWidth(0), mygostyle.Gap(2)).Children(func() {
										ui.Text(func() string { return data.Get().stats[i][0] }).Style(mygostyle.FontSize(11.5), mygostyle.TextColor(t.TextMuted), mygostyle.SingleLine(true))
										ui.Text(func() string { return data.Get().stats[i][1] }).Style(mygostyle.FontSize(13), mygostyle.FontWeight(500), mygostyle.FontFeatures("tnum"), mygostyle.TextColor(k.text), mygostyle.SingleLine(true))
									})
								})
							}
						})
					})
				})
			})
			// Last, over what it covers: the top edge, dragged.
			grip := ui.Box().Key("detail-grip").Style(mygostyle.Position(mygostyle.Absolute), mygostyle.Left(0), mygostyle.Right(0), mygostyle.Top(0), mygostyle.Height(5), mygostyle.Cursor(mygostyle.CursorResizeRow)).
				Label(lang.T("拖动调整商品详情的高度"))
			grip.Draw(func(p *ui.Painter, r ui.Rect) {
				if p.Hovered() || p.Pressed() {
					r.H = 3
					p.Fill(r, k.accent.Alpha(.6), 0)
				}
			})
			onHandleDrag(grip, func(_, dy float32) {
				next := min(max(height.Peek()-dy, detailMinH), min(detailMaxH, room()))
				st.WatchDetailH = float64(next)
				height.Set(next)
			}, a.save, nil)
		})
	})
}

// describe is what a market is and where it trades, under its name in the
// detail: ETH/USDT · 币安永续, 纳指 E-mini · CME · 晚 10 分钟.
func (a *application) describe(sym string) string {
	what := strings.TrimSpace(a.after(sym))
	if !market.IsListed(sym) {
		base, quote := a.names(sym)
		what = base + suffix(quote)
	}
	return strings.TrimPrefix(what+" · "+venue(sym), " · ")
}

// detailStats are, as names and values, what came in about the chart's
// market besides its price: a perpetual's mark price and funding, the price
// its move counts from, the 24 hours' turnover and the newest bar's volume.
// What has not come is left out, never made up.
func (a *application) detailStats(from float64, moved bool) (out [][2]string) {
	sym := a.symbol
	if market.IsPerp(sym) && a.fundingOf == sym {
		out = append(out, [2]string{lang.T("标记价格"), a.commaPrice(sym, a.funding.Mark)},
			[2]string{lang.T("资金费率"), fmt.Sprintf("%+.4f%%", a.funding.Rate*100)})
	}
	if moved && from > 0 {
		name := "今日开盘"
		if market.IsListed(sym) {
			name = "昨收"
		}
		out = append(out, [2]string{lang.T(name), a.commaPrice(sym, from)})
	}
	if q, ok := a.quotes[sym]; ok && !market.IsListed(sym) && q.QuoteVolume > 0 {
		_, quote := a.names(sym)
		out = append(out, [2]string{lang.T("24 小时成交额"), strings.TrimSpace(formatVolume(q.QuoteVolume) + " " + quote)})
	}
	if bars := a.live(); len(bars) > 0 && hasVolume(sym) && bars[len(bars)-1].V > 0 { // the market's now, in a replay too
		iv, _ := intervalOf(a.interval)
		out = append(out, [2]string{lang.F("%s成交量", iv.name()), strings.TrimSpace(formatVolume(bars[len(bars)-1].V) + " " + a.volumeUnit(sym))})
	}
	return out[:min(len(out), 4)]
}
