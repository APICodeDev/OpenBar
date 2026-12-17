package main

import (
	"math"

	mygostyle "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"candle/market"
)

// Visible Range Volume Profile (VPVR): histograms volume across price levels
// within the bars currently in sight, marking the Point of Control (POC) and
// the Value Area (VAH–VAL) behind the candles.

// vpvrBin is one price bucket of a volume profile.
type vpvrBin struct {
	Lo, Hi, Up, Down, Total float64
}

// vpvrProfile is the volume distribution across a range of bars.
type vpvrProfile struct {
	Bins                   []vpvrBin
	POCIdx, VAHIdx, VALIdx int
	POC, VAH, VAL          float64
	MaxVol, TotalVol       float64
}

// computeVPVR divides [minL, maxH] of bars into rows equal price bins,
// allocates each bar's volume proportionally across the bins its [L, H] spans,
// finds the Point of Control (POC), and expands the Value Area around the POC
// until at least vaPct percent of total volume is covered.
func computeVPVR(bars []market.Bar, rows int, vaPct float64) vpvrProfile {
	if len(bars) == 0 || rows <= 0 {
		return vpvrProfile{}
	}
	vaPct = min(max(vaPct, 0), 100)

	minL, maxH := bars[0].L, bars[0].H
	for _, b := range bars[1:] {
		if b.L < minL {
			minL = b.L
		}
		if b.H > maxH {
			maxH = b.H
		}
	}
	if minL >= maxH || math.IsNaN(minL) || math.IsNaN(maxH) {
		return vpvrProfile{}
	}

	step := (maxH - minL) / float64(rows)
	bins := make([]vpvrBin, rows)
	bins[0].Lo = minL
	for i := range rows {
		if i > 0 {
			bins[i].Lo = bins[i-1].Hi
		}
		if i == rows-1 {
			bins[i].Hi = maxH
		} else {
			bins[i].Hi = minL + float64(i+1)*step
		}
	}

	for _, b := range bars {
		if b.V <= 0 || math.IsNaN(b.V) {
			continue
		}
		up := b.C >= b.O
		if b.H <= b.L {
			idx := min(max(int(math.Floor((b.C-minL)/step)), 0), rows-1)
			if up {
				bins[idx].Up += b.V
			} else {
				bins[idx].Down += b.V
			}
			continue
		}
		i0 := min(max(int(math.Floor((b.L-minL)/step)), 0), rows-1)
		i1 := min(max(int(math.Floor((b.H-minL)/step)), 0), rows-1)
		for i0 > 0 && b.L < bins[i0].Lo {
			i0--
		}
		for i0 < rows-1 && b.L >= bins[i0].Hi {
			i0++
		}
		for i1 < rows-1 && b.H > bins[i1].Hi {
			i1++
		}
		for i1 > i0 && b.H <= bins[i1].Lo {
			i1--
		}
		if i0 == i1 {
			if up {
				bins[i0].Up += b.V
			} else {
				bins[i0].Down += b.V
			}
			continue
		}
		span := b.H - b.L
		for k := i0; k <= i1; k++ {
			lo := max(b.L, bins[k].Lo)
			hi := min(b.H, bins[k].Hi)
			if hi <= lo {
				continue
			}
			v := b.V * ((hi - lo) / span)
			if up {
				bins[k].Up += v
			} else {
				bins[k].Down += v
			}
		}
	}

	var totalVol, maxVol float64
	pocIdx := 0
	midIdx := float64(rows-1) / 2
	for i := range bins {
		bins[i].Total = bins[i].Up + bins[i].Down
		totalVol += bins[i].Total
		if bins[i].Total > maxVol || (bins[i].Total == maxVol && math.Abs(float64(i)-midIdx) < math.Abs(float64(pocIdx)-midIdx)) {
			maxVol = bins[i].Total
			pocIdx = i
		}
	}
	if totalVol <= 0 {
		return vpvrProfile{}
	}

	// Expand Value Area from POC by comparing adjacent 2-bin sums above and
	// below (falling back to 1 bin at the edges) until acc reaches target.
	lo, hi := pocIdx, pocIdx
	acc := bins[pocIdx].Total
	target := totalVol * vaPct / 100
	for acc < target && (lo > 0 || hi < rows-1) {
		var aboveVol, belowVol float64
		aboveCount, belowCount := 0, 0
		if hi+1 < rows {
			aboveVol += bins[hi+1].Total
			aboveCount++
			if hi+2 < rows {
				aboveVol += bins[hi+2].Total
				aboveCount++
			}
		}
		if lo-1 >= 0 {
			belowVol += bins[lo-1].Total
			belowCount++
			if lo-2 >= 0 {
				belowVol += bins[lo-2].Total
				belowCount++
			}
		}
		expandAbove := belowCount == 0 || (aboveCount > 0 && aboveVol >= belowVol)
		if expandAbove {
			for s := 0; s < aboveCount && acc < target; s++ {
				hi++
				acc += bins[hi].Total
			}
		} else {
			for s := 0; s < belowCount && acc < target; s++ {
				lo--
				acc += bins[lo].Total
			}
		}
	}

	return vpvrProfile{
		Bins:     bins,
		POCIdx:   pocIdx,
		VAHIdx:   hi,
		VALIdx:   lo,
		POC:      (bins[pocIdx].Lo + bins[pocIdx].Hi) / 2,
		VAH:      bins[hi].Hi,
		VAL:      bins[lo].Lo,
		MaxVol:   maxVol,
		TotalVol: totalVol,
	}
}

func vpvrParams(ind *indicator) (rows int, vaPct, widthPct float64, showVA bool) {
	rows, vaPct, widthPct, showVA = 24, 70, 30, true
	if len(ind.Params) > 0 {
		rows = max(iparam(ind.Params, 0), 1)
	}
	if len(ind.Params) > 1 {
		vaPct = ind.Params[1]
	}
	if len(ind.Params) > 2 {
		widthPct = ind.Params[2]
	}
	if len(ind.Params) > 3 {
		showVA = ind.Params[3] != 0
	}
	return rows, vaPct, widthPct, showVA
}

// visibleSpan is the range of bars currently in sight on the active cell's plot.
func (a *application) visibleSpan() (from, to int, ok bool) {
	bars, _ := a.displayBars()
	n := len(bars)
	if n == 0 {
		return 0, -1, false
	}
	w := a.plotW
	if w <= 0 {
		w = a.bounds.W - axisW
	}
	if w <= 0 {
		return 0, n - 1, true
	}
	v := a.view
	a.clampView(&v, w, n)
	from, to = v.span(w, n)
	if to < from {
		return 0, -1, false
	}
	return from, to, true
}

type vpvrKey struct {
	bars                barStamp
	gen, from, to, rows int
	vaPct               float64
}

type vpvrMemo struct {
	key     vpvrKey
	profile vpvrProfile
}

func (a *application) vpvrProfile(ind *indicator, from, to int) vpvrProfile {
	bars, _ := a.displayBars()
	if from < 0 || to < from || to >= len(bars) {
		return vpvrProfile{}
	}
	rows, vaPct, _, _ := vpvrParams(ind)
	state := a.renderState()
	key := vpvrKey{a.barStamp(bars), a.gen, from, to, rows, vaPct}
	if saved, ok := state.profiles[ind.ID]; ok && saved.key == key {
		return saved.profile
	}
	profile := computeVPVR(bars[from:to+1], rows, vaPct)
	if state.profiles == nil || len(state.profiles) > len(a.indicators) {
		state.profiles = make(map[int64]vpvrMemo)
	}
	state.profiles[ind.ID] = vpvrMemo{key, profile}
	return profile
}

// drawVPVR draws every visible VPVR indicator behind the candles, over the
// whole plot, its bars standing on its right edge.
func (a *application) drawVPVR(p *ui.Painter, plot ui.Rect, bars []market.Bar, from, to int, y func(float64) float32, px float32, mid, snap func(float32) float32) {
	if from < 0 || to < from || to >= len(bars) {
		return
	}
	for i := range a.indicators {
		ind := &a.indicators[i]
		if !a.indShown(ind) || ind.Kind != "vpvr" {
			continue
		}
		k, ok := kindOf(ind.Kind)
		if !ok {
			continue
		}
		_, _, widthPct, showVA := vpvrParams(ind)
		paintProfile(p, a.vpvrProfile(ind, from, to), plot, y, px, mid, snap, profileLook{
			up: ind.color(k, 0), down: ind.downColor(k, 0), poc: ind.color(k, 1), va: ind.color(k, 2),
			pocW: max(ind.width(1), float32(1.5)), vaW: ind.width(2), widthPct: widthPct, showVA: showVA, right: true,
		})
	}
}

// profileLook is how paintProfile paints a volume profile: its colors and
// widths, how wide its longest bar is in percent of its area, whether it
// marks the Value Area, and whether its bars stand on the area's right edge
// or its left.
type profileLook struct {
	up, down, poc, va mygostyle.Color
	pocW, vaW         float32
	widthPct          float64
	showVA, right     bool
	pocStyle          int // the POC line's: lineSolid, lineDashed, lineDotted
}

// paintProfile paints prof across area: the Value Area band, the stacked
// Up/Down volume bars, the VAH/VAL dashed lines and the POC line.
func paintProfile(p *ui.Painter, prof vpvrProfile, area ui.Rect, y func(float64) float32, px float32, mid, snap func(float32) float32, look profileLook) {
	if len(prof.Bins) == 0 || prof.MaxVol <= 0 || area.W <= 0 {
		return
	}
	left, right := area.X, area.X+area.W
	if look.showVA {
		yVAH, yVAL := y(prof.VAH), y(prof.VAL)
		bandTop := max(min(yVAH, yVAL), area.Y)
		bandBot := min(max(yVAH, yVAL), area.Y+area.H)
		if bandBot > bandTop {
			p.Fill(ui.Rect{X: left, Y: bandTop, W: area.W, H: bandBot - bandTop}, look.va.Alpha(0.05), 0)
		}
	}

	maxBarW := area.W * float32(look.widthPct/100)
	for idx, bin := range prof.Bins {
		if bin.Total <= 0 {
			continue
		}
		yTop := snap(y(bin.Hi))
		yBot := snap(y(bin.Lo))
		if yBot < area.Y || yTop > area.Y+area.H || yBot <= yTop {
			continue
		}
		rawH := yBot - yTop
		gap := float32(0)
		if rawH > 3 {
			gap = 1
		}
		barH := max(rawH-gap, px)

		alpha := float32(0.45)
		if look.showVA {
			if idx >= prof.VALIdx && idx <= prof.VAHIdx {
				alpha = 0.55
			} else {
				alpha = 0.22
			}
		}

		totalW := max(maxBarW*float32(bin.Total/prof.MaxVol), px)
		upW := totalW * float32(bin.Up/bin.Total)
		// Down then Up from the edge the bars stand on: Up nearest it.
		edge, out := right, float32(-1)
		if !look.right {
			edge, out = left, 1
		}
		xFar := snap(edge + out*totalW)
		xMid := snap(edge + out*upW)
		if bin.Down > 0 && xMid != xFar {
			p.Fill(ui.Rect{X: min(xMid, xFar), Y: yTop, W: max(xMid, xFar) - min(xMid, xFar), H: barH}, look.down.Alpha(alpha), 0)
		}
		if bin.Up > 0 && xMid != edge {
			p.Fill(ui.Rect{X: min(xMid, edge), Y: yTop, W: max(xMid, edge) - min(xMid, edge), H: barH}, look.up.Alpha(alpha), 0)
		}
	}

	if look.showVA {
		for _, lvl := range []float64{prof.VAH, prof.VAL} {
			if yy := mid(y(lvl)); yy >= area.Y && yy <= area.Y+area.H {
				dash(p, left, yy, right, yy, look.vaW, look.va.Alpha(0.85), "")
			}
		}
	}
	if yPOC := mid(y(prof.POC)); yPOC >= area.Y && yPOC <= area.Y+area.H {
		if look.pocStyle == lineSolid {
			p.Line(left, yPOC, right, yPOC, look.pocW, look.poc)
		} else {
			strokeLine(p, left, yPOC, right, yPOC, look.pocW, look.poc, look.pocStyle)
		}
	}
}

// A fixed range volume profile is a drawing (#114): VPVR's profile of the
// bars between its two points' times, its bars standing on the range's
// left edge, its POC in the drawing's color and line.
const (
	frvpRows      = 24
	frvpValueArea = 70
	frvpWidth     = 30
)

// fixedRange is the profile of the bars d's two points span on m, and the
// box it takes in the plot: from the first bar's left to the last one's
// right, from their highest high down to their lowest low.
func fixedRange(m mapper, d *drawing) (vpvrProfile, ui.Rect, bool) {
	if len(d.Pts) < 2 || len(m.bars) == 0 {
		return vpvrProfile{}, ui.Rect{}, false
	}
	t0, t1 := min(d.Pts[0].T, d.Pts[1].T), max(d.Pts[0].T, d.Pts[1].T)
	i0 := max(int(math.Ceil(m.idx(t0)-1e-9)), 0)
	i1 := min(int(math.Floor(m.idx(t1)+1e-9)), len(m.bars)-1)
	if i1 < i0 {
		return vpvrProfile{}, ui.Rect{}, false
	}
	prof := computeVPVR(m.bars[i0:i1+1], frvpRows, frvpValueArea)
	if len(prof.Bins) == 0 {
		return vpvrProfile{}, ui.Rect{}, false
	}
	half := m.v.spacing / 2
	x0, x1 := m.x(m.bars[i0].T)-half, m.x(m.bars[i1].T)+half
	top, bottom := m.y(prof.Bins[len(prof.Bins)-1].Hi), m.y(prof.Bins[0].Lo)
	return prof, ui.Rect{X: x0, Y: min(top, bottom), W: x1 - x0, H: max(top, bottom) - min(top, bottom)}, true
}

// drawFixedRange paints d's profile over its range of bars.
func drawFixedRange(p *ui.Painter, plot ui.Rect, m mapper, k palette, d *drawing) {
	prof, box, ok := fixedRange(m, d)
	if !ok {
		return
	}
	s := p.Scale()
	area := ui.Rect{X: plot.X + box.X, Y: plot.Y, W: box.W, H: plot.H}
	y := func(price float64) float32 { return plot.Y + m.y(price) }
	mid := func(v float32) float32 { return midPixel(v, s) }
	snap := func(v float32) float32 { return float32(math.Round(float64(v*s))) / s }
	paintProfile(p, prof, area, y, 1/s, mid, snap, profileLook{
		up: mygostyle.Hex(barUp), down: mygostyle.Hex(barDown), poc: drawColor(d, k), va: mygostyle.Hex("#2962ff"),
		pocW: lineWidth(d), vaW: 1, widthPct: frvpWidth, showVA: true, pocStyle: d.Style,
	})
}
