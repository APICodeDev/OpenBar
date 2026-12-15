package main

import "testing"

// The button at the right of the watchlist's bar folds it away to a strip,
// the charts taking the room, and the strip's button at its top brings it
// back as it was.
func TestWatchFold(t *testing.T) {
	a := testApp()
	tt := newTester(a, true)
	bar, _ := tt.Find("打开品种搜索")
	if r, ok := tt.Find("折叠自选列表"); !ok || r.X <= bar.X || r.X+r.W < 1320-16 || r.Y != bar.Y {
		t.Fatalf("the button is at %v, not at the right of the bar, whose search is at %v", r, bar)
	}
	w := a.set.Chart.WatchW
	before := a.plotW
	click(t, tt, "折叠自选列表")
	if !a.set.Chart.WatchFolded {
		t.Fatal("not folded")
	}
	if a.plotW <= before {
		t.Fatalf("the chart is %v wide, was %v", a.plotW, before)
	}
	if r, ok := tt.Find("打开自选列表"); !ok || r.Y > bar.Y+bar.H {
		t.Fatalf("the strip's button is at %v, not at its top", r)
	}
	click(t, tt, "打开自选列表")
	if a.set.Chart.WatchFolded || a.set.Chart.WatchW != w {
		t.Fatalf("opened %v, wide %v, want %v", !a.set.Chart.WatchFolded, a.set.Chart.WatchW, w)
	}
	if a.plotW != before {
		t.Fatalf("the chart is %v wide, was %v", a.plotW, before)
	}
}

// The same, on the band under the charts: it folds down to a strip, the
// charts taking the room.
func TestWatchBandFold(t *testing.T) {
	a := mixedApp()
	a.set.Chart.Watchlist = "bottom"
	tt := newTester(a, false)
	// The button is on the band's top edge, half over the charts, in its middle.
	mid := a.watchBand.X + a.watchBand.W/2
	if r, ok := tt.Find("折叠自选列表"); !ok || r.X+r.W/2 < mid-2 || r.X+r.W/2 > mid+2 {
		t.Fatalf("the button is at %v, not in the middle %v of the band", r, mid)
	}
	h := a.set.Chart.WatchH
	before := a.plotH
	click(t, tt, "折叠自选列表")
	if !a.set.Chart.WatchFolded {
		t.Fatal("not folded")
	}
	if a.plotH <= before {
		t.Fatalf("the chart is %v high, was %v", a.plotH, before)
	}
	click(t, tt, "打开自选列表")
	if a.set.Chart.WatchFolded || a.set.Chart.WatchH != h {
		t.Fatalf("opened %v, high %v, want %v", !a.set.Chart.WatchFolded, a.set.Chart.WatchH, h)
	}
	if a.plotH != before {
		t.Fatalf("the chart is %v high, was %v", a.plotH, before)
	}
}
