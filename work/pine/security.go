package pine

import (
	"math"
	"slices"
	"strconv"
	"strings"

	"candle/lang"
	"candle/market"
)

// request.security on the chart's own market at a longer bar size: the
// chart's bars merged into those of that size, the expression worked out
// on them by a script of its own, and each of the chart's bars given the
// value of the longer bar it is in, as TradingView gives it on bars past.
// Another market, or a shorter bar size, would take bars the chart does
// not have.

// secCall is one request.security in the script.
type secCall struct {
	id        int
	sub       *Script // the expression, run on the longer bars
	sym       func(*Machine) string
	tf        func(*Machine) string
	slots     []int // the sub script's buffers of its values: 1, or a tuple's size
	lookahead func(*Machine) bool
	gaps      func(*Machine) bool
}

// secRun is a secCall worked out on the bars of a run.
type secRun struct {
	of         []int // by chart bar, the longer bar it is in
	sub        *Machine
	long       []market.Bar
	prior      market.Bar // partial aggregate before the last chart bar joined it
	joined     bool
	generation uint64
	n          int
	lastTime   int64
	tf         string
	sym        string
}

var secParams = []string{"symbol", "timeframe", "expression", "gaps", "lookahead", "ignore_invalid_symbol", "currency", "calc_bars_count"}

func (c *compiler) security(x *callX, sc *scope) (cx, error) {
	get := func(name string, at int) expr {
		for i, a := range x.args {
			if a.name == name || a.name == "" && i == at {
				return a.x
			}
		}
		return nil
	}
	for _, a := range x.args {
		if a.name != "" && !ignoredArgs[a.name] && !slices.Contains(secParams, a.name) {
			return cx{}, errAt(a.t, "%s 没有叫 %s 的参数", x.fn, a.name)
		}
	}
	sym, tfX, ex := get("symbol", 0), get("timeframe", 1), get("expression", 2)
	if sym == nil || tfX == nil || ex == nil {
		return cx{}, errAt(x.t, "request.security 要有品种、周期和表达式")
	}
	symV, err := c.expr(sym, sc)
	if err != nil {
		return cx{}, err
	}
	if symV.k != kStr || symV.konst && symV.ks != "" && !strings.HasPrefix(symV.ks, "__ha__:") {
		return cx{}, errAt(sym.at(), "OpenBar 拿不到别的品种的数据（request.security 只支持 syminfo.tickerid）")
	}
	tfv, err := c.expr(tfX, sc)
	if err != nil {
		return cx{}, err
	}
	if tfv.k != kStr {
		return cx{}, errAt(tfX.at(), "request.security 的周期要是文字，如 \"D\"、\"240\"")
	}
	call := &secCall{
		id:        c.s.nsec,
		sym:       symV.s,
		tf:        tfv.s,
		gaps:      func(*Machine) bool { return false },
		lookahead: func(*Machine) bool { return false },
	}
	c.s.nsec++
	lookahead := false
	for _, p := range []struct {
		name string
		at   int
		fn   *func(*Machine) bool
	}{{"gaps", 3, &call.gaps}, {"lookahead", 4, &call.lookahead}} {
		if a := get(p.name, p.at); a != nil {
			v, err := c.expr(a, sc)
			if err != nil {
				return cx{}, err
			}
			if v.k == kFloat {
				*p.fn = func(m *Machine) bool { return truth(v.f(m)) }
				if p.name == "lookahead" && (!v.konst || truth(v.kv)) {
					lookahead = true
				}
			}
		}
	}
	// The expression, compiled as a script of its own: its buffers are of
	// the longer bars. What it reads of this script's it reads in outer.
	sub := &Script{Precision: -1, Format: "inherit", MaxLabels: defaultObjects, MaxLines: defaultObjects, MaxBoxes: defaultObjects, MaxPolylines: defaultObjects,
		src: c.s.src, declared: true, Version: c.s.Version}
	cc := &compiler{s: sub, funcs: c.funcs, methods: c.methods, types: c.types, global: &scope{vars: map[string]*variable{}},
		lazy: c.lazy, version: c.version, assigned: c.assigned, outer: sc, inOuter: map[string]bool{}}
	var v cx
	confirmed := true
	if tu, ok := ex.(*tupleX); ok { // [close[1], time[1]]
		xs := make([]cx, len(tu.xs))
		for j, e := range tu.xs {
			if xs[j], err = cc.expr(e, cc.global); err != nil {
				return cx{}, err
			}
			if xs[j].k != kFloat {
				return cx{}, errAt(e.at(), "request.security 的表达式要是数或 [a, b] 这样的几个数")
			}
			confirmed = confirmed && xs[j].past
		}
		v = cx{k: kTuple, n: len(xs), tu: func(m *Machine) []float64 {
			out := make([]float64, len(xs))
			for j, x := range xs {
				out[j] = x.f(m)
			}
			return out
		}}
	} else if v, err = cc.expr(ex, cc.global); err != nil {
		return cx{}, err
	} else {
		confirmed = v.past
	}
	switch v.k {
	case kFloat:
		slot := cc.slot(seriesBuffer, false)
		call.slots = []int{slot}
		sub.run = append(cc.preRun, func(m *Machine) { m.buf[slot][m.i] = v.f(m) })
	case kTuple:
		slots := make([]int, v.n)
		for j := range slots {
			slots[j] = cc.slot(seriesBuffer, false)
		}
		call.slots = slots
		sub.run = append(cc.preRun, func(m *Machine) {
			for j, t := range v.tu(m) {
				m.buf[slots[j]][m.i] = t
			}
		})
	default:
		return cx{}, errAt(ex.at(), "request.security 的表达式要是数或 [a, b] 这样的几个数")
	}
	cc.finish()
	for _, w := range sub.Warnings {
		c.s.Warnings = append(c.s.Warnings, w)
	}
	c.s.wallClock = c.s.wallClock || sub.wallClock
	c.s.globalTail = c.s.globalTail || sub.globalTail
	c.s.lastHistory = c.s.lastHistory || sub.lastHistory
	// Prior-bar expressions stay fixed within a developing bucket. Nested
	// lookahead can still repaint that history, so retain its invalidation.
	c.s.securityLookahead = c.s.securityLookahead || lookahead && !confirmed || sub.securityLookahead
	call.sub = sub
	if v.k == kFloat {
		out := numX(func(m *Machine) float64 { return m.secValue(call, 0) })
		out.ref = v.ref
		return out, nil
	}
	return cx{k: kTuple, n: v.n, tu: func(m *Machine) []float64 {
		out := make([]float64, v.n)
		for j := range out {
			out[j] = m.secValue(call, j)
		}
		return out
	}}, nil
}

// outerName is name, read by request.security's expression from the script
// around it: a constant, a simple input, an input.source evaluated on the
// higher-timeframe bars, or an immutable top-level series recomputed on them.
func (c *compiler) outerName(t token) (cx, bool, error) {
	if c.outer == nil {
		return cx{}, false, nil
	}
	v := c.outer.find(t.text)
	if v == nil {
		return cx{}, false, nil
	}
	if v.konst != nil {
		k := *v.konst
		k.tok = t
		return k, true, nil
	}
	if v.hasInputSrc {
		j := v.inputSrc
		out := numX(func(m *Machine) float64 {
			r := m.root()
			return m.source(Sources[sourceIdx(r.inputs[j])])
		})
		out.hist = func(m *Machine, k int) float64 {
			if k > m.i {
				return nan
			}
			r := m.root()
			return sourceOf(m.bars[m.i-k], Sources[sourceIdx(r.inputs[j])])
		}
		out.tok = t
		return out, true, nil
	}
	if v.simple && (v.k == kFloat || v.k == kStr) {
		slot := v.slot
		if v.k == kStr {
			return cx{k: kStr, simple: true, tok: t, s: func(m *Machine) string { return m.root().str[slot] }}, true, nil
		}
		return cx{k: kFloat, simple: true, tok: t, ref: v.ref, f: func(m *Machine) float64 { p := m.root(); return p.regs[slot] }}, true, nil
	}
	if v.init != nil && !c.inOuter[t.text] {
		c.inOuter[t.text] = true
		fn, err := c.decl(&declS{t: v.tok, name: t.text, x: v.init}, c.global)
		delete(c.inOuter, t.text)
		if err == nil {
			c.preRun = append(c.preRun, fn)
			out, err := c.name(t, c.global)
			return out, true, err
		}
	}
	return cx{}, true, errAt(t, "request.security 里的 %s 是按图表的 K 线算的，OpenBar 还不能把它搬到别的周期上算", t.text)
}

// secValue is value j of call on the bar m is on.
func (m *Machine) secValue(call *secCall, j int) float64 {
	tf, sym := call.tf(m), call.sym(m)
	r := m.secs[call.id]
	if r == nil || r.generation != m.generation || r.tf != tf || r.sym != sym {
		r = m.secRun(call, r, tf, sym)
		if m.secs == nil {
			m.secs = map[int]*secRun{}
		}
		m.secs[call.id] = r
	}
	lookahead, gaps := call.lookahead(m), call.gaps(m)
	at := func(i int) int {
		if i < 0 {
			return -1
		}
		k := r.of[i]
		if !lookahead && i < len(m.bars)-1 && r.of[i+1] == k {
			k--
		}
		return k
	}
	k := at(m.i)
	if k < 0 || gaps && at(m.i-1) == k {
		return nan
	}
	return r.sub.buf[call.slots[j]][k]
}

// secRun merges the chart's bars into call's longer ones and runs its
// expression on them.
func (m *Machine) secRun(call *secCall, r *secRun, rawTF, rawSym string) *secRun {
	heikin := strings.HasPrefix(rawSym, "__ha__:")
	sym := strings.TrimPrefix(rawSym, "__ha__:")
	if sym != "" && sym != m.env.Ticker {
		panic(&RunError{Bar: m.i, Msg: lang.T("OpenBar 拿不到别的品种的数据（request.security 只支持 syminfo.tickerid）")})
	}
	bars := m.bars
	from, dirty := 0, 0
	if r != nil && r.tf == rawTF && r.sym == rawSym && r.generation+1 == m.generation && m.secFrom > 0 && r.n == m.secFrom+1 && bars[m.secFrom].T == r.lastTime {
		from = m.secFrom
		dirty = r.of[from]
	} else {
		r = &secRun{tf: rawTF, sym: rawSym, sub: &Machine{s: call.sub, parent: m}}
	}
	r.of = append(r.of[:from], make([]int, len(bars)-from)...)
	r.generation = m.generation
	r.n = len(bars)
	r.lastTime = bars[len(bars)-1].T
	tf := rawTF
	if tf == m.env.Period || tfMillis(tf, m.env) <= m.env.IntervalMs {
		tf = "" // the chart's own bars
	}
	long := r.long[:dirty]
	key := int64(math.MinInt64)
	if from > 0 && r.joined {
		long = append(long, r.prior)
		key = bars[from].T
		if tf != "" {
			key = m.periodOf(tf, key)
		}
	}
	for i := from; i < len(bars); i++ {
		b := bars[i]
		k := b.T
		if tf != "" {
			k = m.periodOf(tf, b.T)
		}
		if i == len(bars)-1 {
			r.joined = len(long) > 0 && key == k
			if r.joined {
				r.prior = long[len(long)-1]
			}
		}
		if len(long) == 0 || k != key {
			key = k
			long = append(long, b)
		} else {
			l := &long[len(long)-1]
			l.H, l.L, l.C, l.V = max(l.H, b.H), min(l.L, b.L), b.C, l.V+b.V
		}
		r.of[i] = len(long) - 1
	}
	if heikin {
		for i := dirty; i < len(long); i++ {
			b := long[i]
			haC := (b.O + b.H + b.L + b.C) / 4
			haO := (b.O + b.C) / 2
			if i > 0 {
				haO = (long[i-1].O + long[i-1].C) / 2
			}
			long[i].O, long[i].C = haO, haC
			long[i].H, long[i].L = max(b.H, haO, haC), min(b.L, haO, haC)
		}
	}
	env := m.env
	if tf != "" {
		env.Period, env.IntervalMs, env.LastClosed = tf, tfMillis(tf, m.env), false
	}
	r.long = long
	sub := call.sub.Run(r.sub, long, nil, dirty, env)
	if sub.Err != nil {
		panic(&RunError{Bar: m.i, Msg: "request.security: " + sub.Err.Error()})
	}
	r.sub = sub
	return r
}

func parseTF(tf string) (n int, unit byte, ok bool) {
	tf = strings.TrimSpace(tf)
	if tf == "" {
		return 0, 0, false
	}
	num, u := tf, byte(0)
	if last := tf[len(tf)-1]; last < '0' || last > '9' {
		num, u = tf[:len(tf)-1], last
	}
	n = 1
	if num != "" {
		v, err := strconv.Atoi(num)
		if err != nil || v <= 0 {
			return 0, 0, false
		}
		n = v
	}
	switch u {
	case 0:
		if num == "" {
			return 0, 0, false
		}
		return n, 0, true
	case 'm':
		return n, 0, true
	case 'h', 'H':
		return n * 60, 0, true
	case 's', 'S':
		return n, 'S', true
	case 'd', 'D':
		return n, 'D', true
	case 'w', 'W':
		return n, 'W', true
	case 'M':
		return n, 'M', true
	}
	return 0, 0, false
}

func tfFromSeconds(sec int64) string {
	switch {
	case sec <= 0:
		return ""
	case sec < 60:
		return strconv.FormatInt(sec, 10) + "S"
	case sec%(30*86_400) == 0:
		if n := sec / (30 * 86_400); n > 1 {
			return strconv.FormatInt(n, 10) + "M"
		}
		return "M"
	case sec%(7*86_400) == 0:
		if n := sec / (7 * 86_400); n > 1 {
			return strconv.FormatInt(n, 10) + "W"
		}
		return "W"
	case sec%86_400 == 0:
		if n := sec / 86_400; n > 1 {
			return strconv.FormatInt(n, 10) + "D"
		}
		return "D"
	default:
		return strconv.FormatInt(max(sec/60, 1), 10)
	}
}

// tfMillis is how long a bar of tf is, as "5", "240", "4H", "D", "3D", "W",
// "M" or "30S"; the chart's for "".
func tfMillis(tf string, env Env) int64 {
	n, unit, ok := parseTF(tf)
	if !ok {
		return env.IntervalMs
	}
	switch unit {
	case 0:
		return int64(n) * 60_000
	case 'S':
		return int64(n) * 1000
	case 'D':
		return int64(n) * 86_400_000
	case 'W':
		return int64(n) * 7 * 86_400_000
	case 'M':
		return int64(n) * 30 * 86_400_000
	}
	return env.IntervalMs
}
