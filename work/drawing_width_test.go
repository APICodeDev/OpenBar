package main

import (
	"fmt"
	"reflect"
	"testing"

	"github.com/egoist/mygo/ui"

	"candle/lang"
)

func drawingWidthApp(t *testing.T, dark bool, locale string) (*application, *ui.Tester) {
	t.Helper()
	previousEnglish := lang.English()
	t.Cleanup(func() {
		if previousEnglish {
			lang.Set("en")
		} else {
			lang.Set("zh-CN")
		}
	})
	lang.Set(locale)
	a := testApp()
	a.set.Magnet = false
	tt := newTester(a, dark)
	t.Cleanup(tt.Close)
	clickTool(t, tt, lang.T("趋势线"))
	clickPlot(tt, a, 300, 300)
	clickPlot(tt, a, 600, 200)
	if ds := drawings(a); len(ds) != 1 || ds[0].Width != 2 || a.sel != ds[0].ID {
		t.Fatalf("expected one selected 2px trend line, got %+v, selected %d", ds, a.sel)
	}
	return a, tt
}

func drawingWidthMenuHidden(t *testing.T, tt *ui.Tester, width int) {
	t.Helper()
	_, triggerVisible := tt.Find(lang.T("线宽"))
	texts := tt.Texts()
	for w := 1; w <= 4; w++ {
		label := fmt.Sprintf("%dpx", w)
		count := 0
		for _, text := range texts {
			if text == label {
				count++
			}
		}
		want := 0
		if triggerVisible && w == width {
			want = 1
		}
		if count != want {
			t.Errorf("closed width menu shows %q %d times, want %d", label, count, want)
		}
		if _, ok := tt.Find(lang.F("线宽 %g", float64(w))); ok {
			t.Errorf("legacy inline width %d button is still visible", w)
		}
	}
}

func drawingWidthClosed(t *testing.T, tt *ui.Tester, width int) {
	t.Helper()
	trigger, ok := tt.Find(lang.T("线宽"))
	if !ok {
		t.Fatalf("missing line-width dropdown trigger %q; replace the inline width buttons", lang.T("线宽"))
	}
	label := fmt.Sprintf("%dpx", width)
	current, ok := tt.Find(label)
	if !ok || !tt.HasExactText(label) {
		t.Fatalf("width trigger does not show current value %q", label)
	}
	if current.X < trigger.X || current.Y < trigger.Y || current.X+current.W > trigger.X+trigger.W || current.Y+current.H > trigger.Y+trigger.H {
		t.Errorf("current width %q at %+v is outside its trigger %+v", label, current, trigger)
	}
	drawingWidthMenuHidden(t, tt, width)
}

func drawingWidthOpen(t *testing.T, tt *ui.Tester) {
	t.Helper()
	trigger, ok := tt.Find(lang.T("线宽"))
	if !ok {
		t.Fatalf("missing line-width dropdown trigger %q", lang.T("线宽"))
	}
	click(t, tt, lang.T("线宽"))
	for w := 1; w <= 4; w++ {
		label := fmt.Sprintf("%dpx", w)
		option, ok := tt.Find(label)
		if !ok {
			t.Errorf("open width menu has no %q option", label)
		} else if option.Y < trigger.Y+trigger.H && option.Y+option.H > trigger.Y {
			t.Errorf("%q is in the trigger rather than the open menu: %+v", label, option)
		}
	}
}

func drawingWidthChoose(t *testing.T, a *application, tt *ui.Tester, width int) {
	t.Helper()
	id := a.sel
	drawingWidthOpen(t, tt)
	click(t, tt, fmt.Sprintf("%dpx", width))
	d := a.selected()
	if d == nil || d.ID != id || d.Width != float64(width) {
		t.Fatalf("choosing %dpx for drawing %d left selected drawing %+v", width, id, d)
	}
	drawingWidthClosed(t, tt, width)
}

func TestDrawingWidthDropdown(t *testing.T) {
	for _, locale := range []string{"zh-CN", "en"} {
		for _, dark := range []bool{true, false} {
			theme := map[bool]string{true: "dark", false: "light"}[dark]
			t.Run(locale+"/"+theme, func(t *testing.T) {
				a, tt := drawingWidthApp(t, dark, locale)
				wantLabel := "线宽"
				if locale == "en" {
					wantLabel = "Line width"
				}
				if got := lang.T("线宽"); got != wantLabel {
					t.Fatalf("width trigger translation = %q, want %q", got, wantLabel)
				}
				drawingWidthClosed(t, tt, 2)
				shot(t, tt, "drawing-width-"+locale+"-"+theme+"-closed")
				for width := 1; width <= 4; width++ {
					undo := len(a.undo)
					drawingWidthOpen(t, tt)
					if width == 1 {
						shot(t, tt, "drawing-width-"+locale+"-"+theme+"-open")
					}
					click(t, tt, fmt.Sprintf("%dpx", width))
					if got := drawings(a)[0].Width; got != float64(width) {
						t.Fatalf("chose %dpx, drawing width = %g", width, got)
					}
					drawingWidthClosed(t, tt, width)
					if len(a.undo) != undo+1 {
						t.Fatalf("choosing %dpx added %d undo steps, want 1", width, len(a.undo)-undo)
					}
				}
			})
		}
	}
}

func TestDrawingWidthFollowsSettings(t *testing.T) {
	for _, locale := range []string{"zh-CN", "en"} {
		t.Run(locale, func(t *testing.T) {
			a, tt := drawingWidthApp(t, true, locale)
			drawingWidthClosed(t, tt, 2)
			click(t, tt, lang.T("画线设置"))
			click(t, tt, lang.F("线宽 %g", float64(4)))
			click(t, tt, lang.T("确认"))
			if a.drawDialog || a.selected() == nil || a.selected().Width != 4 {
				t.Fatalf("confirming 4px left settings open %v, selected drawing %+v", a.drawDialog, a.selected())
			}
			drawingWidthClosed(t, tt, 4)
			drawingWidthChoose(t, a, tt, 1)
		})
	}
}

func TestDrawingWidthUndoRedo(t *testing.T) {
	a, tt := drawingWidthApp(t, true, "zh-CN")
	id := a.sel
	drawingWidthClosed(t, tt, 2)
	drawingWidthChoose(t, a, tt, 4)
	check := func(width int) {
		t.Helper()
		ds := drawings(a)
		if len(ds) != 1 || ds[0].ID != id || ds[0].Width != float64(width) || a.sel != id {
			t.Fatalf("expected selected drawing %d at %dpx, got %+v, selected %d", id, width, ds, a.sel)
		}
		drawingWidthClosed(t, tt, width)
	}
	press(tt, ui.Cmd, ui.KeyZ)
	check(2)
	undo, redo := len(a.undo), len(a.redo)
	drawingWidthChoose(t, a, tt, 2)
	if len(a.undo) != undo || len(a.redo) != redo {
		t.Fatalf("reselecting 2px changed history from %d/%d to %d/%d undo/redo steps", undo, redo, len(a.undo), len(a.redo))
	}
	press(tt, ui.Cmd, ui.KeyY)
	check(4)
	drawingWidthChoose(t, a, tt, 3)
	press(tt, ui.Cmd, ui.KeyZ)
	check(4)
	press(tt, ui.Cmd|ui.Shift, ui.KeyZ)
	check(3)
	press(tt, ui.Cmd, ui.KeyZ)
	check(4)
	drawingWidthChoose(t, a, tt, 1)
	check(1)
	press(tt, ui.Cmd, ui.KeyY)
	check(1)
	press(tt, ui.Cmd, ui.KeyZ)
	check(4)
}

func TestDrawingWidthFollowsSelection(t *testing.T) {
	a, tt := drawingWidthApp(t, true, "zh-CN")
	drawingWidthClosed(t, tt, 2)
	first := a.sel
	clickTool(t, tt, lang.T("水平线"))
	clickPlot(tt, a, 400, 400)
	second := a.sel
	if second == first || len(drawings(a)) != 2 {
		t.Fatalf("expected two distinct drawings, got %+v", drawings(a))
	}
	drawingWidthChoose(t, a, tt, 4)
	clickPlot(tt, a, 450, 250)
	if a.sel != first {
		t.Fatalf("clicking the trend line selected %d, want %d", a.sel, first)
	}
	drawingWidthClosed(t, tt, 2)
	drawingWidthChoose(t, a, tt, 1)
	if ds := drawings(a); ds[0].ID != first || ds[0].Width != 1 || ds[1].ID != second || ds[1].Width != 4 {
		t.Fatalf("editing the selected trend line changed the wrong drawing: %+v", ds)
	}
}

func TestDrawingWidthDismiss(t *testing.T) {
	for _, method := range []string{"escape", "outside"} {
		t.Run(method, func(t *testing.T) {
			a, tt := drawingWidthApp(t, true, "zh-CN")
			drawingWidthClosed(t, tt, 2)
			before := cloneDrawings(drawings(a))
			undo, redo := len(a.undo), len(a.redo)
			drawingWidthOpen(t, tt)
			if method == "escape" {
				press(tt, 0, ui.KeyEscape)
			} else {
				clickPlot(tt, a, 300, 450)
			}
			drawingWidthMenuHidden(t, tt, 2)
			if !reflect.DeepEqual(drawings(a), before) || len(a.undo) != undo || len(a.redo) != redo {
				t.Fatalf("%s dismissal changed drawings or history: %+v, undo/redo %d/%d", method, drawings(a), len(a.undo), len(a.redo))
			}
			clickPlot(tt, a, 450, 250)
			drawingWidthClosed(t, tt, 2)
			drawingWidthChoose(t, a, tt, 3)
		})
	}
}
