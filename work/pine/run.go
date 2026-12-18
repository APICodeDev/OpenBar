package pine

import (
	"math"
	"math/bits"
	"time"

	"candle/lang"
	"candle/market"
)

// Script is a compiled indicator: what it declares, and its code.
type Script struct {
	Title, Short string
	Overlay      bool
	Precision    int    // decimals of its values, -1 as the chart's
	Format       string // "inherit", "price", "volume" or "percent"
	Version      int
	Inputs       []Input
	Plots        []Plot
	Hlines       []Hline
	Fills        []Fill
	Bgs          []Bg
	Barcolors    []Barcolor
	Shapes       []Shape
	Alerts       []AlertCond
	HasAlertCall bool
	// ForceOverlay is that something it draws is drawn over the candles,
	// though the script has a pane of its own: see the items' ForceOverlay.
	ForceOverlay bool
	HasLines     bool
	HasBoxes     bool
	HasLabels    bool
	HasPolylines bool
	HasLineFills bool
	HasTables    bool
	MaxLabels    int // the labels, lines and boxes it keeps: see obj.go
	MaxLines     int
	MaxBoxes     int
	MaxPolylines int
	IsStrategy   bool
	Strategy     StrategyConfig
	Warnings     []*Error // what OpenBar skips

	late              func() *Script
	globalTail        bool
	lastHistory       bool
	wallClock         bool
	securityLookahead bool
	uniformPlots      []bool
	plotColors        []float64
	src               string
	declared          bool
	run               []func(*Machine)
	slots             []slotLayout
	nstr              int
	arrays            bool  // it makes arrays
	arrSlots          []int // the var buffers that hold arrays: what they reach lives on to the next bar
	objects           bool  // it makes labels, lines, boxes, points or objects of its own types
	points            bool  // points
	udts              bool  // objects of its own types
	objSlots          []int // the var buffers that hold points or objects of its own types
	nsec              int   // its request.security calls
}

const seriesBuffer = -2 // directly addressed by window functions and security outputs

type slotLayout struct {
	lookback int  // -1 for dynamic indexing, zero for a scalar
	carry    bool // a var starts each bar at its previous value
}

// Input is a setting the script asks for. Its value is a number: a bool's
// 1 or 0, a source's or a string's place in Sources or Options, a color
// packed as Pack does.
type Input struct {
	Kind           string // "int", "float", "bool", "source", "string", "color"
	Title          string
	Def            float64
	Min, Max, Step float64 // NaN when not given
	Options        []string
	NumOptions     []float64
	Fixed          string // a string input without options: not to be set
	Tooltip        string
	Quiet          bool // its display leaves out the status line: not listed in the legend
	// Group heads the inputs it is given to in the settings; those of one
	// Inline share a line there.
	Group, Inline string
}

// Sources are what input.source picks from.
var Sources = []string{"close", "open", "high", "low", "hl2", "hlc3", "ohlc4", "hlcc4", "volume"}

// Plot styles.
const (
	StyleLine = iota
	StyleLineBr
	StyleStep
	StyleHistogram
	StyleColumns
	StyleCircles
	StyleCross
	StyleArea
	StyleAreaBr
	StyleStepBr
	StyleCandles
	StyleBars
)

// Plot is a series the script draws.
type Plot struct {
	Title    string
	Color    uint32 // the color it starts with, when it has one color
	Dynamic  bool   // its color changes from bar to bar
	Style    int
	Width    float64
	Histbase float64
	Hidden   bool // display.none: worked out, not drawn
	// ForceOverlay draws it over the candles, its script in a pane.
	ForceOverlay bool
}

// OHLC tells a plotcandle or plotbar, whose open, high and low are in
// Machine.PlotCandles.
func (p Plot) OHLC() bool { return p.Style == StyleCandles || p.Style == StyleBars }

type CandleSeries struct {
	Open, High, Low []float64
	Wick, Border    []float64
}

// Line styles.
const (
	LineSolid = iota
	LineDashed
	LineDotted
)

// Hline is a level across the pane.
type Hline struct {
	Title string
	Color uint32
	Style int
	Width float64
}

// Fill shades the space between two plots, or two levels.
type Fill struct {
	Title            string
	A, B             int
	Levels, Gradient bool // Levels means A and B are hlines
	Hidden           bool
}

// Bg colors the bars' background.
type Bg struct {
	Title        string
	ForceOverlay bool // over the candles, its script in a pane
}

// Barcolor colors the candles.
type Barcolor struct{ Title string }

// AlertCond is one alertcondition declared by the script.
type AlertCond struct {
	Title, Message string
}

// AlertCall is a bar on which the script called alert().
type AlertCall struct {
	Bar       int
	Message   string
	CloseOnly bool
}

// Shape kinds, locations and sizes.
const (
	ShapeTriangleUp = iota
	ShapeTriangleDown
	ShapeCircle
	ShapeCross
	ShapeXCross
	ShapeArrowUp
	ShapeArrowDown
	ShapeLabelUp
	ShapeLabelDown
	ShapeSquare
	ShapeDiamond
	ShapeFlag
	ShapeChar
)

const (
	LocAboveBar = iota
	LocBelowBar
	LocTop
	LocBottom
	LocAbsolute
)

// Shape marks bars where its series holds, as plotshape, plotchar and
// plotarrow do.
type Shape struct {
	Title     string
	Style     int
	Char      string
	Location  int
	Size      int    // 0 auto, 1 tiny … 5 huge
	Color     uint32 // its fixed color; 0 when it changes by the bar
	Text      string
	TextColor uint32
	Arrow     bool // plotarrow's: up below the bar when positive, down above it when negative
	// ForceOverlay draws it over the candles, its script in a pane.
	ForceOverlay bool
}

// Env is what a script knows of the chart it runs on.
type Env struct {
	ChartBG    float64 // chart.bg_color, packed RGBA
	ChartFG    float64 // chart.fg_color, packed RGBA
	Tick       float64 // syminfo.mintick
	Ticker     string
	IntervalMs int64
	Period     string // timeframe.period: "1", "60", "240", "D", "W"
	Loc        *time.Location
	DayOf      func(t int64) int64 // which trading day the bar opening at t is in
	LastClosed bool                // whether the newest bar is complete
}

// Machine runs a script on bars and holds what it worked out.
type Machine struct {
	Plots       [][]float64 // by plot then bar, NaN for none
	PlotColors  [][]float64 // packed colors, NaN for none: not drawn
	PlotOffset  []int       // bars to the right each plot is drawn
	PlotWidth   []float64
	PlotCandles []CandleSeries
	HlinePrice  []float64
	HlineColor  []float64
	FillColors  [][]float64
	FillTopVal  [][]float64
	FillBotVal  [][]float64
	FillTopCol  [][]float64
	FillBotCol  [][]float64
	BgColors    [][]float64
	BgOff       []int // bars to the right each background is drawn
	BarColors   [][]float64
	BarColorOff []int
	ShapeVals   [][]float64
	ShapeCols   [][]float64
	// ShapeTextCols are the shapes' text colors by bar, NaN where the
	// shape's TextColor holds.
	ShapeTextCols [][]float64
	ShapeOff      []int
	AlertVals     [][]float64
	// Display is where this run shows the plots, levels, fills, backgrounds
	// and shapes whose display leaves something out, by key ("plot:0",
	// "hline:1"): bits of DisplayPane and the others. See Shows.
	Display map[string]int
	// ShowLast are the newest bars the items given show_last are drawn on,
	// by the keys of Off.
	ShowLast   map[string]int
	AlertCalls []AlertCall
	Logs       []LogEntry // the newest maxLogs, oldest first
	Strategy   *StrategyResult
	Err        error // what stopped it

	s             *Script
	bars          []market.Bar
	secFrom       int
	generation    uint64
	prefix        barPrefix
	lastTime      int64
	usedDay       bool
	tradingDays   map[int64]int64
	projectedTime bool
	savedStrings  []string
	savedLogs     []LogEntry
	env           Env
	inputs        []float64
	i, n          int
	regs          []float64
	histories     []int
	masks         []int
	constants     map[uint64][]float64
	writable      [][]float64
	buf           [][]float64
	str           []string
	jump          int
	strat         *strategyState
	arrs          arrays // by id
	obj           objects
	savedObjectID int
	marks         reach
	savedStrat    *strategyState  // working orders and summary as the newest bar began
	savedAt       int             // bar to which the live journal rolls back
	lastFrom      int             // actual start bar of the last Run, for tests
	secs          map[int]*secRun // request.security's longer bars and values, by call
	parent        *Machine        // the script's, for request.security's expression: what it reads of it
}

// Shows is whether item key shows in where (DisplayPane, DisplayStatusLine,
// DisplayPriceScale) on this run.
func (m *Machine) Shows(key string, where int) bool {
	d, ok := m.Display[key]
	return !ok || d&where != 0
}

// Source is the script's text.
func (s *Script) Source() string { return s.src }

// Bars is how many bars the machine has run on.
func (m *Machine) Bars() int { return m.n }

// RunError is a problem met running a script, on a bar.
type RunError struct {
	Bar int
	Msg string
}

func (e *RunError) Error() string { return e.Msg }

const loopLimit = 200_000

func (m *Machine) loop(n int) {
	if n >= loopLimit {
		panic(&RunError{Bar: m.i, Msg: lang.F("循环跑了 %d 次还没停，OpenBar 把它停下了", loopLimit)})
	}
}

func (m *Machine) samePrefix(bars []market.Bar, env Env) bool {
	if m.parent != nil || m.n < 2 || len(bars) < m.n || bars[m.n-1].T != m.lastTime {
		return false
	}
	if m.env.Ticker != env.Ticker || m.env.IntervalMs != env.IntervalMs || m.env.Period != env.Period || m.env.Loc != env.Loc || math.Float64bits(m.env.Tick) != math.Float64bits(env.Tick) {
		return false
	}
	return m.prefix.matches(bars[:m.n-1]) && (!m.usedDay || m.sameCalendar(env))
}

// Closures with the same code can capture different calendars. Verify the
// dates the script actually used. A failing callback is rerun at its bar so
// the VM reports the ordinary script error and location.
func (m *Machine) sameCalendar(env Env) (same bool) {
	if env.DayOf == nil || m.env.DayOf == nil {
		return env.DayOf == nil && m.env.DayOf == nil
	}
	defer func() {
		if recover() != nil {
			same = false
		}
	}()
	for t, day := range m.tradingDays {
		if env.DayOf(t) != day {
			return false
		}
	}
	return true
}

// Runs counts m's runs: its drawings stay as they are between two.
func (m *Machine) Runs() uint64 { return m.generation }

// Run works the script out on bars with the inputs given, from bar from on:
// the bars before it must be those m ran on last. A nil machine, or one of
// another script, starts again from the first bar.
func (s *Script) Run(m *Machine, bars []market.Bar, inputs []float64, from int, env Env) (out *Machine) {
	if s.late != nil {
		return s.late().Run(m, bars, inputs, from, env)
	}
	if env.Loc == nil {
		env.Loc = time.UTC
	}
	if m == nil || m.s != s || m.Err != nil || from < 0 || from > m.n {
		m, from = &Machine{s: s}, 0
	}
	if env.ChartBG == 0 && env.ChartFG == 0 {
		env.ChartBG, env.ChartFG = 0x131722ff, 0xffffffff
	}
	sameInputs := m.setInputs(s, inputs)
	if m.env.ChartBG != env.ChartBG || m.env.ChartFG != env.ChartFG {
		from = 0
	} else if from == 0 && sameInputs && m.samePrefix(bars, env) {
		from = m.n - 1
	}
	resized := len(bars) != m.n
	redrawHistory := s.lastHistory && (resized || m.env.LastClosed != env.LastClosed)
	if from > 0 && (from < m.n-1 || len(bars) < m.n || s.wallClock || resized && (s.globalTail || m.projectedTime) || redrawHistory) {
		from = 0
	}
	if from == m.n && from > 0 {
		from--
	}
	m.secFrom = from
	m.generation++
	// A developing lookahead value can repaint earlier chart bars in its bucket.
	if from > 0 && s.securityLookahead {
		for _, r := range m.secs {
			if r.sub.s.securityLookahead || len(r.of) > 1 && r.of[len(r.of)-1] == r.of[len(r.of)-2] {
				from = 0
				break
			}
		}
	}
	// Arrays, objects, and strategy state change in place: the newest bar
	// runs again from them as they were saved when it began.
	keepAO := s.arrays || s.objects
	keeps := keepAO || s.IsStrategy
	if keeps && from > 0 {
		ok := from == m.savedAt
		if ok {
			if keepAO {
				for id := m.arrs.cutoff + 1; id <= m.arrs.next; id++ {
					delete(m.marks.arrs, id)
				}
				for id := m.savedObjectID + 1; id <= m.obj.next; id++ {
					delete(m.marks.objs, id)
				}
				m.arrs.checkpoint(true)
				m.obj.checkpoint(true)
				m.obj.next = m.savedObjectID
			}
			if s.IsStrategy {
				m.strat = m.savedStrat.checkpoint(m.strat)
			}
		} else {
			from = 0
		}
	}
	if from == 0 {
		m.arrs, m.obj = arrays{byID: map[int][]float64{}}, objects{}
		m.savedStrat, m.savedAt = nil, -1
		m.marks = reach{}
		m.Strategy = nil
		m.AlertCalls, m.Logs = nil, nil
		if m.secFrom == 0 {
			m.usedDay = false
			clear(m.tradingDays)
			m.projectedTime = false
		}
		if s.IsStrategy {
			m.strat = newStrategyState(s.Strategy, len(bars))
		} else {
			m.strat = nil
		}
	} else {
		if m.strat != nil {
			m.strat.ensureLen(len(bars), from)
		}
		copy(m.str, m.savedStrings)
		m.Logs = m.savedLogs
		for n := len(m.AlertCalls); n > 0 && m.AlertCalls[n-1].Bar >= from; n-- {
			m.AlertCalls = m.AlertCalls[:n-1]
		}
	}
	m.lastFrom = from
	out = m
	n := len(bars)
	m.bars, m.env, m.n = bars, env, n
	if n > 0 {
		m.lastTime = bars[n-1].T
	}
	if m.parent == nil {
		m.prefix.remember(bars[:max(0, n-1)], m.secFrom)
	}
	if from == 0 {
		m.str = make([]string, s.nstr)
		if m.secFrom == 0 {
			m.secs = nil
		}
	}
	grow := func(b []float64) []float64 {
		if cap(b) < n {
			capacity := n
			if len(b) > 0 {
				capacity += n/4 + 64
			}
			g := make([]float64, n, capacity)
			copy(g, b[:min(from, len(b))])
			return g
		}
		return b[:n]
	}
	m.writable = m.writable[:0]
	columns := func(bs [][]float64, k int) [][]float64 {
		if len(bs) != k {
			return make([][]float64, k)
		}
		return bs
	}
	growAll := func(bs [][]float64, k int) [][]float64 {
		bs = columns(bs, k)
		for j := range bs {
			bs[j] = grow(bs[j])
			m.writable = append(m.writable, bs[j])
		}
		return bs
	}
	if len(m.buf) != len(s.slots) {
		m.regs = make([]float64, len(s.slots))
		m.masks = make([]int, len(s.slots))
		m.buf = make([][]float64, len(s.slots))
		for j, slot := range s.slots {
			k := slot.lookback
			if k != 0 && k != seriesBuffer {
				m.histories = append(m.histories, j)
			}
		}
	}
	for j, slot := range s.slots {
		k := slot.lookback
		switch {
		case k < 0:
			m.buf[j] = grow(m.buf[j])
			m.masks[j] = -1
		case k > 0 && n > 0 && len(m.buf[j]) <= min(k, n-1):
			size := 1 << bits.Len(uint(min(k, n-1)))
			m.buf[j] = growRing(m.buf[j], size, from)
			m.masks[j] = size - 1
		}
	}
	m.Plots = growAll(m.Plots, len(s.Plots))
	if len(m.PlotCandles) != len(s.Plots) {
		m.PlotCandles = make([]CandleSeries, len(s.Plots))
	}
	for j, p := range s.Plots {
		if p.OHLC() {
			c := &m.PlotCandles[j]
			for _, row := range []*[]float64{&c.Open, &c.High, &c.Low, &c.Wick, &c.Border} {
				*row = grow(*row)
				m.writable = append(m.writable, *row)
			}
		}
	}
	prepare := func(row *[]float64, constant bool, v float64) {
		if constant {
			*row = m.constantSeries(v, n)
			return
		}
		*row = grow(*row)
		m.writable = append(m.writable, *row)
	}
	m.PlotColors = columns(m.PlotColors, len(s.Plots))
	for j := range s.Plots {
		prepare(&m.PlotColors[j], s.uniformPlots[j], s.plotColors[j])
	}
	m.FillColors = columns(m.FillColors, len(s.Fills))
	m.FillTopVal = columns(m.FillTopVal, len(s.Fills))
	m.FillBotVal = columns(m.FillBotVal, len(s.Fills))
	m.FillTopCol = columns(m.FillTopCol, len(s.Fills))
	m.FillBotCol = columns(m.FillBotCol, len(s.Fills))
	for j, f := range s.Fills {
		prepare(&m.FillColors[j], f.Gradient, nan)
		for _, group := range [][][]float64{m.FillTopVal, m.FillBotVal, m.FillTopCol, m.FillBotCol} {
			prepare(&group[j], !f.Gradient, nan)
		}
	}
	m.BgColors = growAll(m.BgColors, len(s.Bgs))
	m.BarColors = growAll(m.BarColors, len(s.Barcolors))
	m.ShapeVals = growAll(m.ShapeVals, len(s.Shapes))
	m.ShapeCols = growAll(m.ShapeCols, len(s.Shapes))
	m.ShapeTextCols = growAll(m.ShapeTextCols, len(s.Shapes))
	m.AlertVals = growAll(m.AlertVals, len(s.Alerts))
	if len(m.PlotOffset) != len(s.Plots) {
		m.PlotOffset, m.PlotWidth = make([]int, len(s.Plots)), make([]float64, len(s.Plots))
		for j, p := range s.Plots {
			m.PlotWidth[j] = p.Width
		}
	}
	if len(m.HlinePrice) != len(s.Hlines) {
		m.HlinePrice = make([]float64, len(s.Hlines))
		m.HlineColor = make([]float64, len(s.Hlines))
	}
	if len(m.ShapeOff) != len(s.Shapes) {
		m.ShapeOff = make([]int, len(s.Shapes))
	}
	if len(m.BgOff) != len(s.Bgs) {
		m.BgOff = make([]int, len(s.Bgs))
	}
	if len(m.BarColorOff) != len(s.Barcolors) {
		m.BarColorOff = make([]int, len(s.Barcolors))
	}
	defer func() {
		if r := recover(); r != nil {
			if e, ok := r.(*RunError); ok {
				m.Err = e
				return
			}
			m.Err = &RunError{Bar: m.i, Msg: lang.F("脚本出错：%v", r)}
		}
	}()
	for i := from; i < n; i++ {
		m.i = i
		for b, slot := range s.slots {
			if slot.lookback == seriesBuffer {
				m.buf[b][i] = math.NaN()
			} else if slot.carry && i > 0 {
				m.regs[b] = m.history(b, 1)
			} else {
				m.regs[b] = math.NaN()
			}
		}
		for _, o := range m.writable {
			o[i] = math.NaN()
		}
		m.jump = 0
		if i == n-1 {
			m.savedStrings = append(m.savedStrings[:0], m.str...)
			m.savedLogs = m.Logs
		}
		if keeps && i == n-1 {
			m.savedAt = i
			if keepAO {
				m.arrs.checkpoint(false)
				m.obj.checkpoint(false)
				m.savedObjectID = m.obj.next
			}
			if m.strat != nil {
				m.savedStrat = m.strat.checkpoint(m.savedStrat)
			}
		}
		if m.strat != nil {
			m.strat.beforeBar(i, bars[i], m.tick())
		}
		runBlock(m, s.run)
		for _, j := range m.histories {
			b := m.buf[j]
			b[i&m.masks[j]] = m.regs[j]
		}
		if m.strat != nil {
			m.strat.afterBar(i, bars[i], m.tick())
		}
		if s.arrays || s.points || s.udts {
			m.sweep()
		}
	}
	if m.strat != nil {
		m.Strategy = m.strat.finalize(bars, m.env, m.Strategy, from)
	}
	return m
}

// Keep the public per-bar view for color readers. Repeated constant columns
// (including unused gradient channels) need only one backing slice per value.
func (m *Machine) constantSeries(v float64, n int) []float64 {
	key := math.Float64bits(v)
	row := m.constants[key]
	if len(row) >= n {
		return row[:n]
	}
	if m.constants == nil {
		m.constants = map[uint64][]float64{}
	}
	start := len(row)
	row = append(row, make([]float64, n-start)...)
	for i := start; i < n; i++ {
		row[i] = v
	}
	m.constants[key] = row
	return row
}

func growRing(b []float64, n, from int) []float64 {
	out := make([]float64, n)
	for i := max(0, from-len(b)); i < from; i++ {
		out[i%n] = b[i%len(b)]
	}
	return out
}

func (m *Machine) history(slot, k int) float64 {
	if k == 0 {
		return m.regs[slot]
	}
	b := m.buf[slot]
	return b[(m.i-k)&m.masks[slot]]
}

// setInputs retains the effective values independently of caller mutations.
func (m *Machine) setInputs(s *Script, in []float64) bool {
	same := len(m.inputs) == len(s.Inputs)
	if !same {
		m.inputs = make([]float64, len(s.Inputs))
	}
	for j, d := range s.Inputs {
		v := d.Def
		if j < len(in) && !math.IsNaN(in[j]) {
			v = in[j]
		}
		same = same && math.Float64bits(v) == math.Float64bits(m.inputs[j])
		m.inputs[j] = v
	}
	return same
}

// Source is the series bar values key names.
func (m *Machine) source(key string) float64 {
	b := m.bars[m.i]
	return sourceOf(b, key)
}

func sourceOf(b market.Bar, key string) float64 {
	switch key {
	case "open":
		return b.O
	case "high":
		return b.H
	case "low":
		return b.L
	case "hl2":
		return (b.H + b.L) / 2
	case "hlc3":
		return (b.H + b.L + b.C) / 3
	case "ohlc4":
		return (b.O + b.H + b.L + b.C) / 4
	case "hlcc4":
		return (b.H + b.L + 2*b.C) / 4
	case "volume":
		return b.V
	}
	return b.C
}

// Pack is a color as scripts keep it.
func Pack(r, g, b, a uint8) float64 {
	return float64(uint32(r)<<24 | uint32(g)<<16 | uint32(b)<<8 | uint32(a))
}

// Unpack is a packed color's channels; ok is false for na.
func Unpack(v float64) (r, g, b, a uint8, ok bool) {
	if math.IsNaN(v) || v < 0 || v > math.MaxUint32 {
		return 0, 0, 0, 0, false
	}
	u := uint32(v)
	return uint8(u >> 24), uint8(u >> 16), uint8(u >> 8), uint8(u), true
}

// Truth is whether a value counts as true: neither 0 nor na.
func Truth(v float64) bool { return truth(v) }

// Bar is bar i the machine ran on.
func (m *Machine) Bar(i int) market.Bar { return m.bars[i] }

func (m *Machine) root() *Machine {
	for m.parent != nil {
		m = m.parent
	}
	return m
}
