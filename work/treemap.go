package main

import (
	"cmp"
	"slices"

	"candle/market"
	"github.com/egoist/mygo/ui"
)

// squarify cuts r into one rectangle per weight, each its weight's share of
// r's area and as near square as keeping the order lets it: the squarified
// treemap of Bruls, Huizing and van Wijk. weights are largest first, above 0.
func squarify(weights []float64, r ui.Rect) []ui.Rect {
	out := make([]ui.Rect, len(weights))
	total := 0.0
	for _, w := range weights {
		total += w
	}
	if total <= 0 || r.W <= 0 || r.H <= 0 {
		return out
	}
	scale := float64(r.W) * float64(r.H) / total
	// worst is the most elongated of a row's rectangles, laid along side.
	worst := func(row []float64, side float64) float64 {
		s, hi, lo := 0.0, row[0], row[0]
		for _, w := range row {
			s, hi, lo = s+w, max(hi, w), min(lo, w)
		}
		s, hi, lo, side = s*scale, hi*scale, lo*scale, side*side
		return max(side*hi/(s*s), s*s/(side*lo))
	}
	for i := 0; i < len(weights); {
		side := float64(min(r.W, r.H))
		j := i + 1
		for best := worst(weights[i:j], side); j < len(weights); j++ {
			w := worst(weights[i:j+1], side)
			if w > best {
				break
			}
			best = w
		}
		area := 0.0
		for _, w := range weights[i:j] {
			area += w * scale
		}
		if r.W >= r.H { // a column down the left
			cw := min(r.W, float32(area/float64(r.H)))
			y := r.Y
			for k := i; k < j; k++ {
				h := float32(weights[k] * scale / float64(cw))
				if k == j-1 {
					h = r.Y + r.H - y
				}
				out[k] = ui.Rect{X: r.X, Y: y, W: cw, H: h}
				y += h
			}
			r.X, r.W = r.X+cw, r.W-cw
		} else { // a row along the top
			rh := min(r.H, float32(area/float64(r.W)))
			x := r.X
			for k := i; k < j; k++ {
				w := float32(weights[k] * scale / float64(rh))
				if k == j-1 {
					w = r.X + r.W - x
				}
				out[k] = ui.Rect{X: x, Y: r.Y, W: w, H: rh}
				x += w
			}
			r.Y, r.H = r.Y+rh, r.H-rh
		}
		i = j
	}
	return out
}

// mktTile is a stock's place on the map, rows[i] of what was laid out.
type mktTile struct {
	r ui.Rect
	i int
}

// mktGroup is a sector's place, its name over its stocks when it has room.
type mktGroup struct {
	name string
	r    ui.Rect
	head float32 // the name's strip, 0 when it has no room or is the only one
}

const (
	mktHead      = 17 // a sector's name over it
	mktSectorGap = 4  // between sectors
)

// layoutMarketMap lays rows out in r: the sectors by their weight, then
// each sector's stocks by theirs. Stocks weighing nothing are left off.
func layoutMarketMap(rows []market.Stock, weight func(market.Stock) float64, r ui.Rect) ([]mktGroup, []mktTile) {
	type group struct {
		name  string
		total float64
		idx   []int
	}
	var groups []*group
	by := map[string]*group{}
	for i, s := range rows {
		w := weight(s)
		if w <= 0 {
			continue
		}
		g := by[s.Sector]
		if g == nil {
			g = &group{name: s.Sector}
			by[s.Sector] = g
			groups = append(groups, g)
		}
		g.total += w
		g.idx = append(g.idx, i)
	}
	slices.SortStableFunc(groups, func(x, y *group) int { return cmp.Compare(y.total, x.total) })
	gw := make([]float64, len(groups))
	for i, g := range groups {
		gw[i] = g.total
		slices.SortStableFunc(g.idx, func(x, y int) int { return cmp.Compare(weight(rows[y]), weight(rows[x])) })
	}
	var outG []mktGroup
	var tiles []mktTile
	for gi, gr := range squarify(gw, r) {
		g := groups[gi]
		if len(groups) > 1 { // the sectors apart, as TradingView keeps them
			gr = ui.Rect{X: gr.X + mktSectorGap/2, Y: gr.Y + mktSectorGap/2, W: max(gr.W-mktSectorGap, 0), H: max(gr.H-mktSectorGap, 0)}
		}
		mg := mktGroup{name: g.name, r: gr}
		inner := gr
		if len(groups) > 1 && gr.H >= 3*mktHead && gr.W >= 48 {
			mg.head = mktHead
			inner.Y, inner.H = inner.Y+mktHead, inner.H-mktHead
		}
		outG = append(outG, mg)
		ws := make([]float64, len(g.idx))
		for k, i := range g.idx {
			ws[k] = weight(rows[i])
		}
		for k, tr := range squarify(ws, inner) {
			tiles = append(tiles, mktTile{r: tr, i: g.idx[k]})
		}
	}
	return outG, tiles
}
