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
