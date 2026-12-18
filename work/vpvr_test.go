package main

import (
	"image/color"
	"math"
	"path/filepath"
	"testing"

	mygostyle "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"candle/lang"
	"candle/market"
)

func TestComputeVPVRConservationAndAccuracy(t *testing.T) {
	// 10 bins over [100, 110]: bin i spans [100+i, 101+i].
	bars := []market.Bar{
		{O: 100.2, H: 102.0, L: 100.0, C: 101.8, V: 200}, // up: 100 in bin 0, 100 in bin 1
		{O: 104.8, H: 105.0, L: 104.0, C: 104.2, V: 900}, // down: 900 in bin 4 (peak)
		{O: 104.5, H: 104.5, L: 104.5, C: 104.5, V: 100}, // flat doji (C==O -> up): 100 in bin 4
		{O: 105.0, H: 107.0, L: 105.0, C: 106.5, V: 400}, // up: 200 in bin 5, 200 in bin 6
		{O: 109.5, H: 110.0, L: 108.0, C: 108.5, V: 200}, // down: 100 in bin 8, 100 in bin 9
	}
	prof := computeVPVR(bars, 10, 70)
	if len(prof.Bins) != 10 {
		t.Fatalf("got %d bins, want 10", len(prof.Bins))
	}

	var wantTotal, wantUp, wantDown float64
	for _, b := range bars {
		wantTotal += b.V
		if b.C >= b.O {
			wantUp += b.V
		} else {
			wantDown += b.V
		}
	}
	var gotTotal, gotUp, gotDown float64
	for _, bin := range prof.Bins {
		if math.Abs((bin.Up+bin.Down)-bin.Total) > 1e-9 {
			t.Fatalf("bin total mismatch: up=%v down=%v total=%v", bin.Up, bin.Down, bin.Total)
		}
		gotTotal += bin.Total
		gotUp += bin.Up
		gotDown += bin.Down
	}
	if math.Abs(gotTotal-wantTotal) > 1e-9 || math.Abs(prof.TotalVol-wantTotal) > 1e-9 {
		t.Fatalf("total volume %v (prof %v), want %v", gotTotal, prof.TotalVol, wantTotal)
	}
	if math.Abs(gotUp-wantUp) > 1e-9 || math.Abs(gotDown-wantDown) > 1e-9 {
		t.Fatalf("up/down split %v/%v, want %v/%v", gotUp, gotDown, wantUp, wantDown)
	}

	// Peak bin is bin 4 ([104, 105]): 100 up + 900 down = 1000 total.
	if prof.POCIdx != 4 || math.Abs(prof.POC-104.5) > 1e-9 || math.Abs(prof.MaxVol-1000) > 1e-9 {
		t.Fatalf("POC idx=%d price=%v maxVol=%v, want 4 / 104.5 / 1000", prof.POCIdx, prof.POC, prof.MaxVol)
	}
	if math.Abs(prof.Bins[4].Up-100) > 1e-9 || math.Abs(prof.Bins[4].Down-900) > 1e-9 {
		t.Fatalf("bin 4 up/down = %v/%v, want 100/900", prof.Bins[4].Up, prof.Bins[4].Down)
	}

	// Value Area must cover >= 70% of total volume (1260 of 1800) and expand upward into bins 5, 6 (vol 400 vs 0 below).
	var vaVol float64
	for i := prof.VALIdx; i <= prof.VAHIdx; i++ {
		vaVol += prof.Bins[i].Total
	}
	if vaVol < prof.TotalVol*0.70-1e-9 {
		t.Fatalf("VA volume %v < 70%% of %v", vaVol, prof.TotalVol)
	}
	if prof.VALIdx != 4 || prof.VAHIdx != 6 || math.Abs(prof.VAL-104) > 1e-9 || math.Abs(prof.VAH-107) > 1e-9 {
		t.Fatalf("VA indices [%d..%d] prices [%v..%v], want [4..6] [104..107]", prof.VALIdx, prof.VAHIdx, prof.VAL, prof.VAH)
	}
}

func TestComputeVPVRPOCTieBreakAndValueAreaEdges(t *testing.T) {
	// Equal max volume in bin 0 and bin 2 out of 5 bins (midpoint = 2): bin 2 wins.
	tieBars := []market.Bar{
		{O: 100, H: 101, L: 100, C: 101, V: 500},
		{O: 102, H: 103, L: 102, C: 103, V: 500},
		{O: 104, H: 105, L: 104, C: 105, V: 10},
	}
	prof := computeVPVR(tieBars, 5, 70)
	if prof.POCIdx != 2 {
		t.Fatalf("tie-break POCIdx = %d, want 2 (closest to midpoint)", prof.POCIdx)
	}

	// 2-bin comparison looks past a 1-bin dip above POC toward a large HVN.
	// 6 bins [100..106]: bin 0=5, bin 1=25, bin 2=30 (POC), bin 3=10, bin 4=25, bin 5=5.
	dipBars := []market.Bar{
		{O: 100, H: 101, L: 100, C: 101, V: 5},
		{O: 101, H: 102, L: 101, C: 102, V: 25},
		{O: 102, H: 103, L: 102, C: 103, V: 30},
		{O: 103, H: 104, L: 103, C: 104, V: 10},
		{O: 104, H: 105, L: 104, C: 105, V: 25},
		{O: 105, H: 106, L: 105, C: 106, V: 5},
	}
	dip := computeVPVR(dipBars, 6, 65)
	// Above 2-bin sum (3+4 = 35) > below 2-bin sum (1+0 = 30), so VA expands to [2..4] (vol 65).
	if dip.POCIdx != 2 || dip.VALIdx != 2 || dip.VAHIdx != 4 {
		t.Fatalf("2-bin lookahead VA [%d..%d] POC %d, want [2..4] POC 2", dip.VALIdx, dip.VAHIdx, dip.POCIdx)
	}

	// POC at bottom edge (bin 0) expands upward cleanly.
	edgeLo := computeVPVR([]market.Bar{
		{O: 100, H: 101, L: 100, C: 101, V: 40},
		{O: 101, H: 104, L: 101, C: 104, V: 60},
	}, 4, 70)
	if edgeLo.POCIdx != 0 || edgeLo.VALIdx != 0 || edgeLo.VAHIdx != 2 {
		t.Fatalf("bottom-edge POC VA [%d..%d] POC %d, want [0..2] POC 0", edgeLo.VALIdx, edgeLo.VAHIdx, edgeLo.POCIdx)
	}

	// POC at top edge (bin 3) expands downward cleanly.
	edgeHi := computeVPVR([]market.Bar{
		{O: 100, H: 103, L: 100, C: 103, V: 60},
		{O: 103, H: 104, L: 103, C: 104, V: 40},
	}, 4, 70)
	if edgeHi.POCIdx != 3 || edgeHi.VAHIdx != 3 || edgeHi.VALIdx != 1 {
		t.Fatalf("top-edge POC VA [%d..%d] POC %d, want [1..3] POC 3", edgeHi.VALIdx, edgeHi.VAHIdx, edgeHi.POCIdx)
	}

	// Real-world random walk conservation across many bars.
	walk := fakeBars(200, 3_600_000)
	wp := computeVPVR(walk, 24, 70)
	var sumV float64
	for _, b := range walk {
		sumV += b.V
	}
	if math.Abs(wp.TotalVol-sumV) > 1e-6 {
		t.Fatalf("walk volume conservation: got %v, want %v", wp.TotalVol, sumV)
	}
	var vaSum float64
	for i := wp.VALIdx; i <= wp.VAHIdx; i++ {
		vaSum += wp.Bins[i].Total
	}
	if vaSum < wp.TotalVol*0.70-1e-6 {
		t.Fatalf("walk VA volume %v < 70%% of %v", vaSum, wp.TotalVol)
	}
}

func TestComputeVPVREdgeCases(t *testing.T) {
	cases := []struct {
		name string
		bars []market.Bar
		rows int
	}{
		{"empty", nil, 24},
		{"zero rows", []market.Bar{{O: 10, H: 12, L: 9, C: 11, V: 100}}, 0},
		{"zero volume", []market.Bar{{O: 10, H: 12, L: 9, C: 11, V: 0}, {O: 11, H: 13, L: 10, C: 12, V: 0}}, 24},
		{"flat range", []market.Bar{{O: 10, H: 10, L: 10, C: 10, V: 100}, {O: 10, H: 10, L: 10, C: 10, V: 50}}, 24},
	}
	for _, tc := range cases {
		if prof := computeVPVR(tc.bars, tc.rows, 70); len(prof.Bins) != 0 {
			t.Errorf("%s: got %d bins, want 0", tc.name, len(prof.Bins))
		}
	}
}

func TestVPVRUIEndToEnd(t *testing.T) {
	a := testApp()
	a.file = filepath.Join(t.TempDir(), "settings.json")
	a.set.Chart.Volume = false // isolate VPVR pixels cleanly
	tt := newTester(a, true)

	// Baseline pixels in the right margin of the plot (where defaultView().offset = 6 leaves no candles).
	rightStrip := ui.Rect{X: chartLeft(a) + a.plotW - 36, Y: chartTop(a) + 20, W: 34, H: a.plotH - 40}
	bg := paletteFor(true).bg
	notBg := func(c color.RGBA) bool { return !near8(c, bg, 12) }
	basePixels := countPixels(tt.Image(), rightStrip, notBg)

	// 1. Add VPVR via top bar "指标" -> search "成交量分布" -> click "添加 VPVR".
	click(t, tt, "指标")
	click(t, tt, "搜索指标")
	tt.Type("成交量分布")
	tt.Frame()
	tt.Frame()
	click(t, tt, "添加 VPVR")
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	tt.Frame()

	if len(a.indicators) != 1 || a.indicators[0].Kind != "vpvr" {
		t.Fatalf("indicators after adding VPVR: %+v", a.indicators)
	}
	ind := &a.indicators[0]
	kind, _ := kindOf("vpvr")
	if _, ok := tt.Find("VPVR 24 70 30"); !ok {
		t.Fatal("legend row VPVR 24 70 30 not found")
	}

	// 2. Verify legend displays POC, VAH, VAL for the visible span.
	from, to, ok := a.visibleSpan()
	if !ok {
		t.Fatal("visibleSpan returned false")
	}
	prof := a.vpvrProfile(ind, from, to)
	if len(prof.Bins) != 24 {
		t.Fatalf("visible profile has %d bins, want 24", len(prof.Bins))
	}
	pocText := a.valueText(kind, prof.POC)
	vahText := a.valueText(kind, prof.VAH)
	valText := a.valueText(kind, prof.VAL)
	for _, want := range []string{"POC " + pocText, "VAH " + vahText, "VAL " + valText} {
		if !tt.HasText(want) {
			t.Fatalf("legend missing %q; texts=%v", want, tt.Texts())
		}
	}

	// 3. Verify VPVR renders visible histogram/line pixels in the right strip of the plot.
	tt.MoveTo(testPoint(0, 0))
	tt.Frame()
	shot(t, tt, "vpvr-dark")
	img := tt.Image()
	vpvrPixels := countPixels(img, rightStrip, notBg)
	if vpvrPixels-basePixels < 500 {
		t.Fatalf("expected VPVR bars on right edge of plot: got %d non-bg pixels (baseline %d)", vpvrPixels, basePixels)
	}

	// Verify POC axis tag draws in POC color on the price axis when IndValues is enabled.
	pocCol := ind.color(kind, 1)
	axisRect := ui.Rect{X: chartLeft(a) + a.plotW + 1, Y: chartTop(a), W: axisW - 2, H: a.plotH}
	pocTagPixels := countPixels(img, axisRect, func(c color.RGBA) bool {
		return near8(c, pocCol, 30)
	})
	if pocTagPixels < 200 {
		t.Fatalf("expected POC price axis tag in %v, got %d pixels", pocCol, pocTagPixels)
	}

	// Verify POC axis tag disappears when IndValues is disabled.
	a.set.Chart.IndValues = false
	a.publishUI()
	tt.Frame()
	tt.Frame()
	if got := countPixels(tt.Image(), axisRect, func(c color.RGBA) bool { return near8(c, pocCol, 30) }); got != 0 {
		t.Fatalf("POC axis tag still drew %d pixels with IndValues=false", got)
	}
	a.set.Chart.IndValues = true
	a.publishUI()
	tt.Frame()
	tt.Frame()

	// 4. Pan and zoom -> verify POC/VAH/VAL update dynamically.
	a.view.offset -= 180 // pan far left to older bars
	a.cell.repaintData()
	tt.Frame()
	tt.Frame()
	from2, to2, _ := a.visibleSpan()
	prof2 := a.vpvrProfile(ind, from2, to2)
	if prof2.POC == prof.POC && prof2.VAH == prof.VAH && prof2.VAL == prof.VAL {
		t.Fatal("panning 180 bars left did not change visible profile")
	}
	if !tt.HasText("POC " + a.valueText(kind, prof2.POC)) {
		t.Fatalf("legend did not update POC after pan; want %s", a.valueText(kind, prof2.POC))
	}

	a.view.spacing = 24 // zoom in closely
	a.cell.repaintData()
	tt.Frame()
	tt.Frame()
	from3, to3, _ := a.visibleSpan()
	prof3 := a.vpvrProfile(ind, from3, to3)
	if !tt.HasText("POC " + a.valueText(kind, prof3.POC)) {
		t.Fatalf("legend did not update POC after zoom; want %s", a.valueText(kind, prof3.POC))
	}

	// 5. Indicator Settings: edit rows & toggle Show Value Area, test Cancel then Confirm, verify persistence.
	hoverRow(t, tt, "VPVR 24 70 30")
	click(t, tt, "指标设置")
	if !a.indDialog {
		t.Fatal("指标设置 did not open for VPVR")
	}
	r, ok := tt.Find("VPVR 行数")
	if !ok {
		t.Fatal("VPVR 行数 input not found")
	}
	tt.ClickAt(testPoint(r.X+30, r.Y+r.H/2))
	tt.Frame()
	press(tt, ui.Cmd, ui.KeyA)
	for _, ch := range "48" {
		tt.Type(string(ch))
		tt.Frame()
	}
	click(t, tt, "VPVR 显示价值区")
	if ind.Params[0] != 48 || ind.Params[3] != 0 {
		t.Fatalf("while editing VPVR: params=%v", ind.Params)
	}
	click(t, tt, "取消")
	if ind.Params[0] != 24 || ind.Params[3] != 1 {
		t.Fatalf("after cancel: params=%v", ind.Params)
	}

	hoverRow(t, tt, "VPVR 24 70 30")
	click(t, tt, "指标设置")
	r, _ = tt.Find("VPVR 行数")
	tt.ClickAt(testPoint(r.X+30, r.Y+r.H/2))
	tt.Frame()
	press(tt, ui.Cmd, ui.KeyA)
	for _, ch := range "48" {
		tt.Type(string(ch))
		tt.Frame()
	}
	click(t, tt, "VPVR 显示价值区")
	click(t, tt, "确认")
	if ind.Params[0] != 48 || ind.Params[3] != 0 {
		t.Fatalf("after confirm: params=%v", ind.Params)
	}
	if _, ok := tt.Find("VPVR 48 70 30"); !ok {
		t.Fatal("legend did not update to VPVR 48 70 30")
	}
	if tt.HasText("VAH ") || tt.HasText("VAL ") {
		t.Fatal("VAH/VAL still shown in legend after disabling 显示价值区")
	}

	// Persistence check: reload settings.json and verify VPVR settings survived.
	loaded := loadSettings(a.file)
	if len(loaded.Charts) == 0 || len(loaded.Charts[0].Indicators) != 1 {
		t.Fatalf("persisted indicators: %+v", loaded.Charts)
	}
	savedInd := loaded.Charts[0].Indicators[0]
	if savedInd.Kind != "vpvr" || savedInd.Params[0] != 48 || savedInd.Params[3] != 0 {
		t.Fatalf("reloaded VPVR = %+v", savedInd)
	}

	// 6. Toggle visibility and delete in Object Tree.
	a.view = defaultView()
	tt.MoveTo(testPoint(0, 0))
	tt.Frame()
	tt.Frame()
	a.openTree()
	tt.Frame()
	tt.Frame()
	if !tt.HasText("成交量分布") {
		t.Fatal("Object Tree does not list VPVR")
	}
	click(t, tt, "隐藏指标")
	if !ind.Hidden {
		t.Fatal("Object Tree hide button did not hide VPVR")
	}
	a.treeOpen = false
	a.publishUI()
	tt.MoveTo(testPoint(0, 0))
	tt.Frame()
	tt.Frame()
	if hiddenPixels := countPixels(tt.Image(), rightStrip, notBg); hiddenPixels != basePixels {
		t.Fatalf("hidden VPVR still drew %d pixels (baseline %d)", hiddenPixels, basePixels)
	}
	a.openTree()
	tt.Frame()
	tt.Frame()
	click(t, tt, "删除指标")
	if len(a.indicators) != 0 {
		t.Fatalf("Object Tree delete left indicators: %+v", a.indicators)
	}
	a.treeOpen = false
	a.publishUI()
	tt.Frame()
	tt.Frame()

	// 7. English mode shows no Chinese in list, legend, or settings dialog.
	lang.Set("en")
	t.Cleanup(func() { lang.Set("") })
	a.addIndicator(kind)
	tt.Frame()
	tt.Frame()
	a.openIndicator(a.indicators[0].ID)
	tt.Frame()
	tt.Frame()
	for _, s := range tt.Texts() {
		if han(s) {
			t.Errorf("Chinese leaked in English VPVR settings: %q", s)
		}
	}
	for _, want := range []string{"Inputs", "Style", "Visibility", "Volume Profile", "Rows", "Value area %", "Width %", "Show value area"} {
		if !tt.HasText(want) {
			t.Errorf("English VPVR settings missing %q; texts=%v", want, tt.Texts())
		}
	}
	click(t, tt, "Style")
	if !tt.HasText("Value area") {
		t.Errorf("English VPVR Style tab missing the plot %q; texts=%v", "Value area", tt.Texts())
	}
	for _, s := range tt.Texts() {
		if han(s) {
			t.Errorf("Chinese leaked in English VPVR Style tab: %q", s)
		}
	}
	click(t, tt, "Visibility")
	for _, s := range tt.Texts() {
		if han(s) {
			t.Errorf("Chinese leaked in English VPVR Visibility tab: %q", s)
		}
	}
	if !tt.HasText("Show on these intervals:") {
		t.Errorf("English VPVR Visibility tab missing the intervals heading; texts=%v", tt.Texts())
	}
	a.closeIndicator(false)
}

// TestFixedRangeVolumeProfile draws 固定范围成交量分布 from the tools'
// column over a stretch of bars (#114): it keeps the two bars' times, its POC
// is VPVR's over those bars alone, drawn in orange across the stretch and
// not past it, and a click on the profile selects it.
func TestFixedRangeVolumeProfile(t *testing.T) {
	a, tt := drawApp(t)
	a.file = filepath.Join(t.TempDir(), "settings.json")
	a.view.spacing = 10
	tt.Frame()
	tt.Frame()
	m := a.mapper()
	n := len(m.bars)
	i0, i1 := n-60, n-20
	x0, x1 := m.v.x(i0, m.w, n), m.v.x(i1, m.w, n)

	clickTool(t, tt, "固定范围成交量分布")
	clickPlot(tt, a, x0, 200)
	clickPlot(tt, a, x1, 260)
	ds := drawings(a)
	if len(ds) != 1 || ds[0].Kind != "vprange" || ds[0].Pts[0].T != m.bars[i0].T || ds[0].Pts[1].T != m.bars[i1].T {
		t.Fatalf("drawn: %+v", ds)
	}
	want := computeVPVR(m.bars[i0:i1+1], 24, 70)

	// Off it, a click clears the selection; on it, selects it again.
	clickPlot(tt, a, x1+80, 300)
	if a.sel != 0 {
		t.Fatalf("a click off the profile left %d selected", a.sel)
	}
	img := tt.Image()
	yPOC := m.y(want.POC)
	orange := func(x float32) bool {
		wx, wy := win(a, x, yPOC)
		for dy := -1; dy <= 1; dy++ {
			if near8(img.RGBAAt(int(wx), int(wy)+dy), mygostyle.Color(hx("#ff9800")), 40) {
				return true
			}
		}
		return false
	}
	if !orange((x0+x1)/2) || !orange(x1-4) {
		t.Fatalf("no POC at %v across the range", want.POC)
	}
	if orange(x1 + 40) {
		t.Fatal("the POC runs on past the range")
	}
	clickPlot(tt, a, (x0+x1)/2, yPOC)
	if a.sel != ds[0].ID {
		t.Fatalf("a click on the profile selects %d, want %d", a.sel, ds[0].ID)
	}
	shot(t, tt, "frvp")
}
