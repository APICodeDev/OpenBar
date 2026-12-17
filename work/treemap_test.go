package main

import (
	"math"
	"testing"

	"github.com/egoist/mygo/ui"

	"candle/market"
)

// Each rectangle takes its weight's share of the area, inside the whole and
// clear of the others, and none is a sliver when the weights are alike.
func TestSquarify(t *testing.T) {
	r := ui.Rect{X: 10, Y: 20, W: 600, H: 400}
	weights := []float64{60, 60, 40, 30, 20, 10, 6, 4, 2, 1}
	total := 233.0
	rs := squarify(weights, r)
	for i, q := range rs {
		want := weights[i] / total * float64(r.W*r.H)
		if got := float64(q.W * q.H); math.Abs(got-want) > want*0.01+1 {
			t.Errorf("%d: area %.0f, want %.0f", i, got, want)
		}
		if q.X < r.X-0.01 || q.Y < r.Y-0.01 || q.X+q.W > r.X+r.W+0.01 || q.Y+q.H > r.Y+r.H+0.01 {
			t.Errorf("%d: %+v outside %+v", i, q, r)
		}
		for j := range i {
			o := rs[j]
			if q.X+0.01 < o.X+o.W && o.X+0.01 < q.X+q.W && q.Y+0.01 < o.Y+o.H && o.Y+0.01 < q.Y+q.H {
				t.Errorf("%d %+v overlaps %d %+v", i, q, j, o)
			}
		}
	}
	for i, q := range squarify([]float64{1, 1, 1, 1}, ui.Rect{W: 200, H: 200}) {
		if q.W != 100 || q.H != 100 {
			t.Errorf("four alike: %d is %+v, want a 100 square", i, q)
		}
	}
}

// Stocks are laid out within their sector, each sector named over them
// when there are several; the weightless are left off.
func TestLayoutMarketMap(t *testing.T) {
	rows := []market.Stock{
		{ID: "a", Sector: "能源", Cap: 100},
		{ID: "b", Sector: "金融", Cap: 300},
		{ID: "c", Sector: "能源", Cap: 100},
		{ID: "d", Sector: "金融", Cap: 0},
	}
	cap := func(s market.Stock) float64 { return s.Cap }
	groups, tiles := layoutMarketMap(rows, cap, ui.Rect{W: 500, H: 300})
	if len(groups) != 2 || groups[0].name != "金融" || groups[1].name != "能源" || groups[0].head != mktHead {
		t.Fatalf("groups %+v, want 金融 then 能源, named", groups)
	}
	if len(tiles) != 3 {
		t.Fatalf("tiles %+v, want a, b and c", tiles)
	}
	for _, tl := range tiles {
		g := groups[0]
		if rows[tl.i].Sector == "能源" {
			g = groups[1]
		}
		if tl.r.Y < g.r.Y+g.head || tl.r.X < g.r.X || tl.r.X+tl.r.W > g.r.X+g.r.W+0.01 || tl.r.Y+tl.r.H > g.r.Y+g.r.H+0.01 {
			t.Errorf("%s %+v outside its sector %+v", rows[tl.i].ID, tl.r, g)
		}
	}
	if groups, _ := layoutMarketMap(rows[:1], cap, ui.Rect{W: 500, H: 300}); groups[0].head != 0 {
		t.Errorf("a sector alone is named: %+v", groups)
	}
}
