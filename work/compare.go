package main

import (
	"context"
	"math"
	"slices"
	"sort"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"candle/lang"
	"candle/market"
)

// Multi-symbol compare and overlay: plots one or more symbols on top of the
// main chart, normalized to the first visible bar so percentage performance
// can be compared directly across any of OpenBar's asset classes.

var compareColors = []string{"#ff9800", "#ab47bc", "#00bcd4", "#ec407a", "#66bb6a", "#ffca28"}

// compareSpec is a comparison symbol as settings.json keeps it on a chart.
type compareSpec struct {
	Symbol string
	Color  hexColor
	Hidden bool `json:",omitempty"`
}

// compareSeries is a comparison symbol live on a cell, with its fetched bars,
// backfill status, and live stream cancellation handle.
type compareSeries struct {
	Symbol      string
	Color       hexColor
	Hidden      bool
	Bars        []market.Bar
	Loading     bool
	Older       bool
	AtStart     bool
	OlderFailed time.Time
	Err         string
	Interval    string
	ctx         context.Context
	stop        context.CancelFunc
	projection  compareProjection
}

type compareProjection struct {
	base, comp      barStamp
	from, to        int
	percent, valid  bool
	prices, changes []float64
}

func (cl *cell) project(cs *compareSeries, base []market.Bar, from, to int, percent bool) ([]float64, []float64, bool) {
	m := &cs.projection
	b, c := cl.barStamp(base), stampBars(cs.Bars)
	if m.base != b || m.comp != c || m.from != from || m.to != to || m.percent != percent {
		prices, changes, _, ok := projectCompare(base, cs.Bars, from, to, percent)
		*m = compareProjection{b, c, from, to, percent, ok, prices, changes}
	}
	return m.prices, m.changes, m.valid
}

func (cs *compareSeries) color() s.Color {
	return cs.Color.or(s.Hex(compareColors[0]))
}

// fixCompares drops invalid, self-referential, or duplicate entries and gives
// any entry missing a color one from compareColors.
func fixCompares(list []compareSpec, mainSym string) []compareSpec {
	if len(list) == 0 {
		return nil
	}
	var out []compareSpec
	seen := map[string]bool{mainSym: true}
	for _, sp := range list {
		if sp.Symbol == "" || seen[sp.Symbol] {
			continue
		}
		seen[sp.Symbol] = true
		if !sp.Color.set() {
			sp.Color = hexColor(s.Hex(compareColors[len(out)%len(compareColors)]))
		}
		out = append(out, sp)
	}
	return out
}

// projectCompare aligns comp's closes onto base over the visible window
// [from..to] (plus one bar past each edge for smooth line clipping) and
// normalizes them from the first visible bar refIdx where both base and comp
// have positive closes.
//
// When pctScale is true and base[from].C > 0, projected values anchor to
// base[from].C so that (projected[i]/base[from].C - 1)*100 equals pctVals[i]
// even when comp starts mid-viewport (refIdx > from). On linear/log scales
// (pctScale == false), projected values anchor to base[refIdx].C so the line
// meets the primary candle at refIdx.
//
// projected[i] holds refBase * (compClose/refComp) and pctVals[i] holds
// (compClose/refComp - 1) * 100; bars before comp starts or outside the window
// are math.NaN().
func projectCompare(base []market.Bar, comp []market.Bar, from, to int, pctScale bool) (projected []float64, pctVals []float64, refIdx int, ok bool) {
	n := len(base)
	if n == 0 {
		return nil, nil, -1, false
	}
	projected = make([]float64, n)
	pctVals = make([]float64, n)
	nan := math.NaN()
	for i := range n {
		projected[i] = nan
		pctVals[i] = nan
	}
	if len(comp) == 0 || from > to || from >= n || to < 0 {
		return projected, pctVals, -1, false
	}
	from = max(from, 0)
	to = min(to, n-1)
	if from > to {
		return projected, pctVals, -1, false
	}

	lo := max(from-1, 0)
	hi := min(to+1, n-1)
	matched := make([]float64, hi-lo+1)
	j := sort.Search(len(comp), func(k int) bool { return comp[k].T > base[lo].T }) - 1
	for i := lo; i <= hi; i++ {
		t := base[i].T
		if j >= 0 && comp[j].T > t {
			j = sort.Search(len(comp), func(k int) bool { return comp[k].T > t }) - 1
		}
		for j+1 < len(comp) && comp[j+1].T <= t {
			j++
		}
		if j >= 0 && comp[j].C > 0 {
			matched[i-lo] = comp[j].C
		} else {
			matched[i-lo] = nan
		}
	}

	refIdx = -1
	for i := from; i <= to; i++ {
		if base[i].C > 0 && !math.IsNaN(matched[i-lo]) && matched[i-lo] > 0 {
			refIdx = i
			break
		}
	}
	if refIdx < 0 {
		return projected, pctVals, -1, false
	}

	refBase := base[refIdx].C
	if pctScale && base[from].C > 0 {
		refBase = base[from].C
	}
	refComp := matched[refIdx-lo]
	for i := lo; i <= hi; i++ {
		cc := matched[i-lo]
		if math.IsNaN(cc) || cc <= 0 {
			continue
		}
		ratio := cc / refComp
		pctVals[i] = (ratio - 1) * 100
		projected[i] = refBase * ratio
	}
	return projected, pctVals, refIdx, true
}

func (a *application) hasCompare(sym string) bool {
	return slices.ContainsFunc(a.compares, func(cs *compareSeries) bool { return cs.Symbol == sym })
}

func (a *application) nextCompareColor() hexColor {
	used := map[hexColor]bool{}
	for _, cs := range a.compares {
		used[cs.Color] = true
	}
	for _, hex := range compareColors {
		c := hexColor(s.Hex(hex))
		if !used[c] {
			return c
		}
	}
	return hexColor(s.Hex(compareColors[len(a.compares)%len(compareColors)]))
}

// openCompareSearch opens the symbol search dialog in compare mode.
func (a *application) openCompareSearch() {
	defer a.publishUI()
	if a.symSearch {
		a.symSearchCompare = true
		return
	}
	a.clearSearch()
	a.query, a.symSearch, a.symSearchCompare = "", true, true
	a.qb.seed = ""
}

func (a *application) compareBarFeed(sym string) market.Feed {
	if a.compareFeed != nil {
		return a.compareFeed(sym)
	}
	return a.barFeed(sym)
}

func (a *application) clearCompareAutoPct() {
	for _, cl := range a.cells {
		cl.compareAutoPct = false
	}
}

func (a *application) restoreCompareScale() {
	if len(a.compares) != 0 || !a.compareAutoPct || a.set.Chart.Scale != "percent" {
		return
	}
	// Keep percent scale while another shown pane still carries a compare overlay,
	// transferring ownership of the auto-percent flag to that pane.
	for _, cl := range a.cells[:a.shownCells()] {
		if len(cl.compares) > 0 {
			cl.compareAutoPct = true
			a.compareAutoPct = false
			return
		}
	}
	a.set.Chart.Scale = ""
	a.compareAutoPct = false
	for _, cl := range a.cells {
		cl.scale = prices{}
		cl.scaleMode = ""
	}
}

// addCompare overlays sym onto the active cell, switching linear scale to
// percent so percentage returns can be compared directly.
func (a *application) addCompare(sym string) {
	if sym == "" || sym == a.symbol || a.hasCompare(sym) {
		return
	}
	cs := &compareSeries{
		Symbol: sym,
		Color:  a.nextCompareColor(),
	}
	a.compares = append(a.compares, cs)
	if a.set.Chart.Scale == "" {
		a.set.Chart.Scale = "percent"
		a.compareAutoPct = true
		a.scale = prices{}
	}
	a.fetchCompare(cs)
	a.save()
}

// removeCompare stops any in-flight fetch/stream for sym and removes it from the cell.
func (a *application) removeCompare(sym string) {
	i := slices.IndexFunc(a.compares, func(cs *compareSeries) bool { return cs.Symbol == sym })
	if i < 0 {
		return
	}
	cs := a.compares[i]
	if cs.stop != nil {
		cs.stop()
		cs.stop = nil
	}
	cs.ctx = nil
	cs.Loading = false
	cs.Older = false
	a.compares = slices.Delete(slices.Clone(a.compares), i, i+1)
	a.restoreCompareScale()
	a.save()
}

// toggleCompare hides or shows sym on the cell.
func (a *application) toggleCompare(sym string) {
	i := slices.IndexFunc(a.compares, func(cs *compareSeries) bool { return cs.Symbol == sym })
	if i < 0 {
		return
	}
	a.compares[i].Hidden = !a.compares[i].Hidden
	a.save()
}

// stopCompares cancels every active comparison fetch and stream on the current cell.
func (a *application) stopCompares() {
	for _, cs := range a.compares {
		if cs.stop != nil {
			cs.stop()
			cs.stop = nil
		}
		cs.ctx = nil
		cs.Loading = false
		cs.Older = false
	}
}

// loadCompares fetches bars and starts live streams for any comparison symbol
// on the current cell that has not yet loaded for the cell's interval or whose
// stream is stopped.
func (a *application) loadCompares() {
	for _, cs := range a.compares {
		if cs.Interval != a.interval {
			cs.Bars = nil
			cs.AtStart = false
			cs.Older = false
			cs.OlderFailed = time.Time{}
		}
		if len(cs.Bars) == 0 || cs.Interval != a.interval || cs.stop == nil {
			a.fetchCompare(cs)
		}
	}
}

func (a *application) fetchCompare(cs *compareSeries) {
	if cs.stop != nil {
		cs.stop()
		cs.stop = nil
	}
	ctx, stop := context.WithCancel(context.Background())
	cs.ctx = ctx
	cs.stop = stop
	cs.Loading = len(cs.Bars) == 0
	cs.Older = false
	cs.Err = ""
	if cs.Interval != a.interval {
		cs.AtStart = false
		cs.OlderFailed = time.Time{}
	}
	cs.Interval = a.interval
	c, sym, iv, feed := a.cell, cs.Symbol, a.interval, a.compareBarFeed(cs.Symbol)
	_, known := a.infos[sym]
	if !known {
		a.spawn(func() { a.lookup(ctx, []string{sym}) })
	}
	alive := func() bool {
		return ctx.Err() == nil && cs.stop != nil && cs.ctx == ctx && slices.Contains(c.compares, cs) && c.interval == iv
	}
	a.spawn(func() {
		bars, err := feed.Klines(ctx, sym, iv, 0, 1000)
		if ctx.Err() != nil {
			return
		}
		a.postStream("", c, func() {
			if !alive() {
				return
			}
			cs.Loading = false
			if c.chartEl.Valid() {
				c.legendRevision.Update(func(v uint64) uint64 { return v + 1 })
			}
			if err != nil {
				cs.Err = shorten(errText(err), 120)
				stop()
				cs.stop = nil
				cs.ctx = nil
				return
			}
			if len(cs.Bars) == 0 || len(bars) == 0 || bars[0].T > cs.Bars[len(cs.Bars)-1].T {
				cs.Bars = slices.Clone(bars)
				cs.AtStart = len(bars) < 1000
			} else {
				cs.Bars, _ = merge(cs.Bars, bars)
				if len(bars) < 1000 && bars[0].T <= cs.Bars[0].T {
					cs.AtStart = true
				}
			}
			cs.Err = ""
		})
		if err != nil {
			return
		}
		pause := time.Second
		for {
			heard := false
			_ = feed.Stream(ctx, sym, iv, func(bar market.Bar, _ bool, _ int64) {
				heard = true
				a.postStream("", c, func() {
					if !alive() {
						return
					}
					cs.Bars, _ = merge(cs.Bars, []market.Bar{bar})
				})
			})
			if ctx.Err() != nil {
				return
			}
			if heard {
				pause = time.Second
			}
			select {
			case <-ctx.Done():
				return
			case <-time.After(pause):
			}
			pause = min(pause*2, 30*time.Second)
			if got, err := feed.Klines(ctx, sym, iv, 0, 1000); err == nil && len(got) > 0 {
				if ctx.Err() != nil {
					return
				}
				a.postStream("", c, func() {
					if !alive() {
						return
					}
					if len(cs.Bars) == 0 || got[0].T > cs.Bars[len(cs.Bars)-1].T {
						cs.Bars = slices.Clone(got)
						cs.AtStart = len(got) < 1000
						return
					}
					cs.Bars, _ = merge(cs.Bars, got)
				})
			}
		}
	})
}

// loadOlderCompares backfills earlier bars for comparison symbols whose loaded
// history starts after the primary chart's earliest bar.
func (a *application) loadOlderCompares() {
	if len(a.bars) == 0 || len(a.compares) == 0 {
		return
	}
	firstT := a.bars[0].T
	c, iv := a.cell, a.interval
	for _, cs := range a.compares {
		if cs.Loading || cs.Older || cs.AtStart || len(cs.Bars) == 0 || firstT >= cs.Bars[0].T {
			continue
		}
		if cs.Interval != "" && cs.Interval != iv {
			continue
		}
		if time.Since(cs.OlderFailed) < 15*time.Second {
			continue
		}
		if cs.ctx == nil {
			cs.ctx, cs.stop = context.WithCancel(context.Background())
		}
		cs.Older = true
		ctx, sym, end, feed := cs.ctx, cs.Symbol, cs.Bars[0].T-1, a.compareBarFeed(cs.Symbol)
		cs := cs
		alive := func() bool {
			return ctx.Err() == nil && cs.stop != nil && cs.ctx == ctx && slices.Contains(c.compares, cs) && c.interval == iv
		}
		a.spawn(func() {
			got, err := feed.Klines(ctx, sym, iv, end, 1000)
			if ctx.Err() != nil {
				return
			}
			a.postStream("", c, func() {
				if !alive() {
					return
				}
				cs.Older = false
				if err != nil {
					cs.OlderFailed = time.Now()
					return
				}
				if len(got) == 0 {
					cs.AtStart = true
					return
				}
				prevFirst := int64(math.MaxInt64)
				if len(cs.Bars) > 0 {
					prevFirst = cs.Bars[0].T
				}
				cs.Bars, _ = merge(slices.Clone(got), cs.Bars)
				if len(got) < 1000 || (len(cs.Bars) > 0 && cs.Bars[0].T >= prevFirst) {
					cs.AtStart = true
				}
			})
		})
	}
}

// compareDisplayName is the concise symbol name shown in compare legends and pills.
func (a *application) compareDisplayName(sym string) string {
	base, quote := a.names(sym)
	name := base + suffix(quote)
	if tag := exchangeTag(sym); tag != "" {
		name += " · " + tag
	}
	if market.IsPerp(sym) {
		name += " " + a.perpKind(sym)
	}
	return name
}

type projectedCompare struct {
	cs   *compareSeries
	proj []float64
	pct  []float64
}

func (a *application) projectCompares(bars []market.Bar, from, to int, pct bool) []projectedCompare {
	if len(a.compares) == 0 {
		return nil
	}
	state := a.renderState()
	clear(state.compares)
	out := state.compares[:0]
	for _, cs := range a.compares {
		if cs.Hidden || len(cs.Bars) == 0 {
			continue
		}
		proj, pctVals, ok := a.project(cs, bars, from, to, pct)
		if !ok {
			continue
		}
		out = append(out, projectedCompare{cs: cs, proj: proj, pct: pctVals})
	}
	state.compares = out
	return out
}

// compareRange widens lo and hi to cover all visible non-hidden comparison
// series projected over bars[from..to], skipping non-positive values in log mode.
func compareRange(cmps []projectedCompare, from, to int, lo, hi float64, log bool) (float64, float64) {
	for _, pc := range cmps {
		for i := max(from, 0); i <= min(to, len(pc.proj)-1); i++ {
			if v := pc.proj[i]; !math.IsNaN(v) && (!log || v > 0) {
				lo, hi = min(lo, v), max(hi, v)
			}
		}
	}
	return lo, hi
}

// drawCompares strokes every visible comparison line across the plot.
func drawCompares(p *ui.Painter, cmps []projectedCompare, x func(int) float32, y func(float64) float32, from, to int) {
	for _, pc := range cmps {
		strokeSeries(p, x, y, pc.proj, from, to, 0, 1.8, pc.cs.color(), lineSolid)
	}
}

// compareTags emits right price-axis tags for each visible comparison series'
// latest visible value.
func compareTags(cmps []projectedCompare, from, to int, y func(float64) float32, priceText func(float64) string, pct bool, top, bottom float32) []axisTag {
	var tags []axisTag
	for _, pc := range cmps {
		lastI := -1
		for i := min(to, len(pc.proj)-1); i >= max(from, 0); i-- {
			if !math.IsNaN(pc.proj[i]) {
				lastI = i
				break
			}
		}
		if lastI < 0 {
			continue
		}
		yy := y(pc.proj[lastI])
		if yy < top || yy > bottom {
			continue
		}
		text := priceText(pc.proj[lastI])
		if pct {
			text = pctText(pc.pct[lastI], 2)
		}
		tags = append(tags, axisTag{y: yy, text: text, c: pc.cs.color()})
	}
	return tags
}

// compareLegendRow renders a comparison series' row in the main chart legend,
// with its color dot, display name, hover eye/trash actions, and percentage return.
func (a *application) compareLegendRow(t *ui.Theme, k palette, cs *compareSeries, i int) {
	owner := a.cell
	sym := cs.Symbol
	name := a.compareDisplayName(sym)
	row := ui.Row().Key("cmp-"+sym).Style(s.Height(22), s.Padding(0, 4), s.Gap(4), s.Align(s.Center), s.Radius(4)).
		Label(lang.F("对比 %s", name))
	if cs.Err != "" {
		row.Tooltip(cs.Err)
	}
	hovered := ui.NewSignal(false)
	row.OnHover(hovered.Set)
	row.Style(s.Hover(s.Background(a.set.Chart.Background.or(k.bg)), s.BorderWidth(1), s.BorderColor(k.line)))
	row.Children(func() {
		col := cs.color()
		dotCol, nameCol := col, t.Text
		if cs.Hidden {
			dotCol, nameCol = col.Alpha(0.35), t.TextMuted.Alpha(0.6)
		}
		ui.Box().Style(s.Width(8), s.Height(8), s.Radius(4), s.NoShrink(true), s.Background(dotCol))
		fixedText(ui.Span{Text: name, Style: s.Of(s.FontSize(12), s.FontWeight(500), s.TextColor(nameCol))}).Style(s.Margin(0, 2, 0, 0))
		ui.Show(func() bool { return hovered.Get() || cs.Hidden }, func() {
			if cs.Hidden {
				legendButton(t, k, "cmp-eye-"+sym, "显示对比", eyeOffIcon).OnClick(func() {
					a.on(owner, func() { a.toggleCompare(sym) })
				})
			} else {
				legendButton(t, k, "cmp-eye-"+sym, "隐藏对比", eyeIcon).OnClick(func() {
					a.on(owner, func() { a.toggleCompare(sym) })
				})
			}
		})
		ui.Show(hovered, func() {
			legendButton(t, k, "cmp-del-"+sym, "移除对比", trashIcon).OnClick(func() {
				a.on(owner, func() { a.removeCompare(sym) })
			})
		})
		if cs.Hidden {
			return
		}
		switch {
		case cs.Loading:
			fixedText(span(lang.T("加载中…"), 12, t.TextMuted, 0)).Style(s.Margin(0, 4))
		case cs.Err != "":
			fixedText(span(lang.T("对比没加载上"), 12, k.down, 0)).Style(s.Margin(0, 4))
		default:
			a.legendReadout(func(i int) []ui.Span {
				valText, valCol := "—", t.TextMuted
				bars, _ := a.displayBars()
				if from, to, ok := a.visibleSpan(); ok && len(bars) > 0 && len(cs.Bars) > 0 {
					pct := a.set.Chart.Scale == "percent" && from >= 0 && from < len(bars) && bars[from].C > 0
					if _, pctVals, ok := a.project(cs, bars, from, to, pct); ok {
						idx := min(max(i, 0), len(pctVals)-1)
						v := pctVals[idx]
						if math.IsNaN(v) {
							for j := min(to, len(pctVals)-1); j >= max(from, 0); j-- {
								if !math.IsNaN(pctVals[j]) {
									v = pctVals[j]
									break
								}
							}
						}
						if !math.IsNaN(v) {
							valText, valCol = pctText(v, 2), col
						}
					}
				}
				return []ui.Span{span(valText, 12, valCol, 600)}
			}).Style(s.Margin(0, 4))
		}
	})
}
