package main

import (
	"fmt"
	"testing"

	"candle/market"
)

// A wick is a point wide in whole device pixels, as TradingView's: one on a
// 1x screen, two on a Retina one, where one device pixel read faint (#76).
// Every pixel of it is the candle's color, and it runs down the body's middle.
// The bars chart's lines are as wide.
func TestWickIsAPointWide(t *testing.T) {
	for _, typ := range []string{"", "bars"} {
		for _, scale := range []float32{1, 2, 3} {
			t.Run(fmt.Sprintf("%q %gx", typ, scale), func(t *testing.T) {
				a := testApp()
				a.set.Chart.Type, a.set.Chart.Volume = typ, false
				a.set.Chart.Title, a.set.Chart.Values, a.set.Chart.Change = false, false, false
				a.bars = make([]market.Bar, 120)
				for i := range a.bars {
					a.bars[i] = market.Bar{T: int64(i) * 3600000, O: 100, H: 110, L: 90, C: 101, V: 1}
				}
				tt := newTester(a, false)
				defer tt.Close()
				tt.SetScale(scale)
				tt.Frame()
				img := tt.Image()
				up := paletteFor(false).up
				r := a.chartEl.Bounds()
				x0, x1 := int(r.X*scale), int((r.X+a.plotW)*scale)
				y0, y1 := int(r.Y*scale), int((r.Y+a.plotH)*scale)
				// The widest run of the up color is a body (the bars' close
				// tick); a few pixels above its top, the run over it is the wick.
				runAt := func(y, from, to int) (int, int) {
					start, w := -1, 0
					for x := from; x < to; x++ {
						if c := img.RGBAAt(x, y); c.R == up.R && c.G == up.G && c.B == up.B && c.A == 255 {
							if start < 0 {
								start = x
							}
							w++
						} else if start >= 0 {
							break
						}
					}
					return start, w
				}
				bodyX, bodyW, bodyY := -1, 0, 0
				for y := y0; y < y1; y++ {
					for x := x0; x < x1; {
						s, w := runAt(y, x, x1)
						if s < 0 {
							break
						}
						if w > bodyW {
							bodyX, bodyW, bodyY = s, w, y
						}
						x = s + w
					}
				}
				if bodyX < 0 {
					t.Fatal("no candle drawn")
				}
				// The last price's line runs along the bodies' tops: a body is
				// measured a little inside it.
				bodyX, bodyW = runAt(bodyY+int(3*scale), bodyX, x1)
				wickX, wickW := runAt(bodyY-int(4*scale), bodyX-int(scale), bodyX+bodyW+int(scale))
				if want := int(scale); wickW != want {
					t.Fatalf("the wick is %d device pixels wide, want %d", wickW, want)
				}
				if typ == "" && 2*wickX+wickW != 2*bodyX+bodyW {
					t.Fatalf("the wick at %d+%d is off the body at %d+%d", wickX, wickW, bodyX, bodyW)
				}
			})
		}
	}
}
