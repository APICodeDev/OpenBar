package main

import (
	"math"
	"testing"

	"candle/market"
)

// chanPath is bars walking straight between the turning points, eight bars
// to a leg, each bar's range a little wider than its body.
func chanPath(turns ...float64) []market.Bar {
	var bars []market.Bar
	for i := 1; i < len(turns); i++ {
		for s := range 8 {
			o := turns[i-1] + (turns[i]-turns[i-1])*float64(s)/8
			c := turns[i-1] + (turns[i]-turns[i-1])*float64(s+1)/8
			bars = append(bars, makeBar(len(bars), o, max(o, c)+0.2, min(o, c)-0.2, c))
		}
	}
	return bars
}

// 缠论 finds the zone three overlapping strokes make, and the type-3 buy
// point where the pullback after leaving it stays above it; it draws the
// same objects bar by bar as in one run.
func TestChanZoneAndThirdBuy(t *testing.T) {
	bars := chanPath(100, 80, 90, 84, 92, 85, 105, 95, 115, 105, 112)
	_, m := runShippedScript(t, "chan", bars, nil)

	boxes := m.Boxes()
	if len(boxes) == 0 {
		t.Fatal("no zone")
	}
	z := boxes[0]
	if math.Abs(z.Top-90) > 0.5 || math.Abs(z.Bottom-84) > 0.5 {
		t.Fatalf("zone %.2f–%.2f, want 84–90: the overlap of the first three strokes", z.Bottom, z.Top)
	}
	var buys, sells int
	for _, lb := range m.Labels() {
		switch lb.Text {
		case "3B":
			buys++
			if math.Abs(lb.Y-95) > 0.5 || lb.Y <= z.Top {
				t.Fatalf("3B at %.2f, want the pullback's low 95, above the zone's top %.2f", lb.Y, z.Top)
			}
		case "3S":
			sells++
		default:
			if han(lb.Text) {
				t.Errorf("label %q is Chinese", lb.Text)
			}
		}
	}
	if buys != 1 || sells != 0 {
		t.Fatalf("%d 3B and %d 3S, want one 3B", buys, sells)
	}

	k, _ := kindOf("chan")
	if n := len(k.script.Alerts); n != 7 {
		t.Fatalf("%d alert conditions, want 7", n)
	}
	assertIncrementalObjectsMatch(t, "chan", bars, nil)
}

// The pullback that makes a type-3 buy point is the first stroke of the next
// zone (#73): from its top at 105 down to 95, up to 115 and down to 98, the
// zone is 98–105, beginning at that top, not 98–115 from the strokes after.
func TestChanZoneAfterThirdBuyStartsWithThePullback(t *testing.T) {
	bars := chanPath(100, 80, 90, 84, 92, 85, 105, 95, 115, 98, 125, 118, 130)
	_, m := runShippedScript(t, "chan", bars, nil)
	boxes := m.Boxes()
	if len(boxes) != 2 {
		t.Fatalf("%d zones, want two: %+v", len(boxes), boxes)
	}
	z := boxes[1]
	if math.Abs(z.Top-105) > 0.5 || math.Abs(z.Bottom-98) > 0.5 {
		t.Fatalf("zone %.2f–%.2f, want 98–105", z.Bottom, z.Top)
	}
	if math.Abs(bars[z.Left].H-105.2) > 0.01 {
		t.Fatalf("the zone begins at bar %d (high %.2f), not at the pullback's top", z.Left, bars[z.Left].H)
	}
	assertIncrementalObjectsMatch(t, "chan", bars, nil)
}

// Strokes alternate up and down, and each spans at least the bars the
// input asks between its fractals.
func TestChanStrokesAlternate(t *testing.T) {
	bars := chanPath(100, 80, 90, 84, 92, 85, 105, 95, 115, 105, 112, 90, 98, 70)
	_, m := runShippedScript(t, "chan", bars, nil)
	prev, strokes := 0.0, 0
	for _, l := range m.Lines() {
		if l.Width != 1 {
			continue
		}
		strokes++
		d := math.Copysign(1, l.Y2-l.Y1)
		if d == prev {
			t.Fatalf("two strokes the same way in a row: %+v", l)
		}
		if l.X2-l.X1 < 4 {
			t.Fatalf("stroke over %d bars: %+v", l.X2-l.X1, l)
		}
		prev = d
	}
	if strokes < 10 {
		t.Fatalf("%d strokes for 13 legs", strokes)
	}
}

// A stroke runs from its highest high to its lowest low (#73): after a top,
// a lower low two bars on is too near to end a stroke, and a later bottom
// above it cannot end one either, so the up stroke carries on to the next
// higher top.
func TestChanStrokeEndsAtItsExtreme(t *testing.T) {
	bars := chanPath(120, 100, 130)
	for _, b := range [][4]float64{
		{130, 131, 128, 129}, // the top
		{129, 129.5, 122, 123},
		{123, 126, 110, 112}, // a lower low, two bars after the top
		{112, 127, 115, 125},
		{125, 128, 119, 127},
		{126, 126, 118, 119},
		{119, 123, 116, 117}, // a bottom far enough on, above that low
		{117, 127, 120, 126},
	} {
		bars = append(bars, makeBar(len(bars), b[0], b[1], b[2], b[3]))
	}
	for i := 1; i <= 8; i++ {
		bars = append(bars, makeBar(len(bars), 125+2*float64(i), 127+2*float64(i), 121+2*float64(i), 126+2*float64(i)))
	}
	for i := 1; i <= 8; i++ {
		bars = append(bars, makeBar(len(bars), 143-2*float64(i), 143.5-2*float64(i), 140-2*float64(i), 141-2*float64(i)))
	}
	assertStrokesSpanTheirBars(t, bars)
}

// A top past where the last stroke began, too near its bottom for a stroke
// of its own, breaks that stroke (笔破坏, #73): the stroke before it runs on
// to the new top, and the fall after starts there.
func TestChanStrokeBroken(t *testing.T) {
	bars := chanPath(120, 100, 130)
	for _, b := range [][4]float64{
		{130, 131, 128, 129}, // the top
		{129, 129.5, 126, 127},
		{127, 127.5, 124, 125},
		{125, 125.5, 122, 123},
		{123, 123.5, 120, 121}, // a bottom four bars on: a stroke
		{121, 124, 120.5, 123},
		{123, 133, 122, 132}, // past the top, two bars on
		{132, 132.5, 128, 129},
	} {
		bars = append(bars, makeBar(len(bars), b[0], b[1], b[2], b[3]))
	}
	for i := 1; i <= 8; i++ {
		bars = append(bars, makeBar(len(bars), 129-3*float64(i), 129.5-3*float64(i), 126-3*float64(i), 126.5-3*float64(i)))
	}
	for i := 1; i <= 6; i++ {
		bars = append(bars, makeBar(len(bars), 103+2*float64(i), 105.5+2*float64(i), 102.5+2*float64(i), 105+2*float64(i)))
	}
	assertStrokesSpanTheirBars(t, bars)
}

// assertStrokesSpanTheirBars fails when a stroke has a bar between its ends
// reaching past them.
func assertStrokesSpanTheirBars(t *testing.T, bars []market.Bar) {
	t.Helper()
	_, m := runShippedScript(t, "chan", bars, nil)
	strokes := 0
	for _, l := range m.Lines() {
		if l.Width != 1 {
			continue
		}
		strokes++
		hi, lo := max(l.Y1, l.Y2), min(l.Y1, l.Y2)
		for i := l.X1; i <= l.X2; i++ {
			if bars[i].H > hi || bars[i].L < lo {
				t.Fatalf("stroke %.2f→%.2f over bars %d–%d, but bar %d reaches %.2f–%.2f", l.Y1, l.Y2, l.X1, l.X2, i, bars[i].L, bars[i].H)
			}
		}
	}
	if strokes == 0 {
		t.Fatal("no stroke")
	}
	assertIncrementalObjectsMatch(t, "chan", bars, nil)
}

// 605098's days from 02-12 to 05-22 of 2026 (#91): the rise from the 42.30
// low of 03-04 to the 66.80 high of 04-23 is one stroke. Its pullback from
// 54.24 to 48.15 is no stroke, as a lower low (46.88) lies between, so no
// 3B stands on it.
func TestChanStrokeOverAShallowPullback(t *testing.T) {
	var bars []market.Bar
	for _, b := range [][4]float64{
		{46.59, 46.59, 45.6, 46.07},
		{46.18, 46.18, 44.73, 44.85},
		{45.26, 45.88, 43.15, 43.99},
		{43.7, 44.21, 43.1, 44.03},
		{43.96, 44.8, 43.55, 43.85},
		{43.85, 43.9, 43, 43.68},
		{43.64, 45.2, 43.05, 44.8},
		{45.22, 47.5, 44.27, 44.54},
		{44.15, 44.5, 42.3, 43.6},
		{45.14, 48.26, 44.7, 48.26},
		{48.2, 49.16, 47.18, 48.49},
		{48.23, 50.96, 47.7, 50.36},
		{50.6, 51.5, 49, 50.35},
		{50.96, 51.75, 50.35, 51.11},
		{50.67, 52.86, 50.36, 52.22},
		{51.93, 53.99, 51.63, 52.72},
		{52.44, 53.8, 51.8, 53.75},
		{53.77, 54.24, 50.5, 51.78},
		{51.78, 53.59, 51.03, 53},
		{51.96, 52.99, 48.2, 49.8},
		{49.8, 51.19, 48.62, 48.77},
		{47.99, 49.35, 46.88, 47.3},
		{48.3, 50.04, 47.51, 49.85},
		{49.5, 50.04, 49.03, 49.82},
		{49.75, 50.99, 49.03, 49.37},
		{48.98, 49.59, 48.5, 49.09},
		{48.82, 50.8, 48.15, 50.53},
		{50.56, 51.85, 49.2, 49.85},
		{49.92, 50.5, 48.58, 50.2},
		{50, 50.96, 49.14, 50.71},
		{50.8, 52.11, 50.41, 52.05},
		{52.32, 53, 51.15, 52.2},
		{52.62, 54, 51.93, 54},
		{53.36, 54.18, 52.56, 53.15},
		{53.3, 54.57, 52.5, 54.33},
		{54.57, 55.3, 51.27, 51.71},
		{51.52, 52.51, 50.62, 51.68},
		{55, 57.15, 54.67, 57.15},
		{58.88, 61.37, 58.36, 60.27},
		{60.25, 62.35, 59.62, 60.83},
		{60.79, 61.8, 59.26, 59.75},
		{59.85, 64.68, 59.8, 64.1},
		{64.1, 64.1, 61.03, 63.84},
		{64.68, 66.8, 63.41, 65.1},
		{65, 65.3, 62.5, 63.95},
		{63.89, 64.93, 63.35, 63.85},
		{59.91, 63.68, 59.45, 61.32},
		{60.9, 61.45, 58.88, 59.7},
		{59.69, 60.2, 58.67, 58.75},
		{58.73, 59.6, 57.16, 58.98},
		{58, 58.72, 57.55, 58.2},
		{58.7, 58.98, 57.44, 58.48},
		{59.47, 59.88, 58.02, 58.48},
		{58.4, 62.44, 57.6, 62.44},
		{61.04, 61.75, 58.54, 60},
		{59.8, 60.77, 57.76, 58.41},
		{58.3, 58.77, 56.3, 57.3},
		{56.45, 57.19, 55.27, 55.8},
		{55.88, 56.5, 54.5, 55.22},
		{55.2, 55.53, 54.19, 54.54},
		{54.97, 55.01, 52.75, 53.07},
		{53.83, 53.83, 51, 52.06},
	} {
		bars = append(bars, makeBar(len(bars), b[0], b[1], b[2], b[3]))
	}
	_, m := runShippedScript(t, "chan", bars, nil)
	rise := false
	for _, l := range m.Lines() {
		if l.Width != 1 {
			continue
		}
		if l.Y1 == 42.30 && l.Y2 == 66.80 {
			rise = true
		}
		if l.Y1 == 54.24 || l.Y2 == 48.15 {
			t.Errorf("a stroke over the pullback: %.2f→%.2f over bars %d–%d", l.Y1, l.Y2, l.X1, l.X2)
		}
	}
	if !rise {
		t.Error("no stroke from 42.30 to 66.80")
	}
	for _, lb := range m.Labels() {
		if lb.Text == "3B" {
			t.Errorf("3B at bar %d, %.2f", lb.X, lb.Y)
		}
	}
	assertStrokesSpanTheirBars(t, bars)
}
