package main

import (
	"encoding/json"
	s "github.com/egoist/mygo/style"
	"image/color"
	"math"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"candle/lang"
)

func drawingColorApp(t *testing.T, dark bool) (*application, *ui.Tester) {
	t.Helper()
	a := testApp()
	a.file = filepath.Join(t.TempDir(), "settings.json")
	a.set.Drawings = map[string][]drawing{a.symbol: {{
		ID: 1, Kind: "hline", Width: 2, Color: hx("#2962ff80"),
		Pts: []point{{T: a.bars[len(a.bars)-20].T, P: 80000}},
	}}}
	a.sel, a.nextID = 1, 1
	tt := newTester(a, dark)
	t.Cleanup(tt.Close)
	return a, tt
}

func openDrawingColors(t *testing.T, tt *ui.Tester, label string) {
	t.Helper()
	click(t, tt, label)
	if _, ok := tt.Find("#F23645"); !ok {
		t.Fatal("drawing color trigger did not open the preset palette (#F23645 is missing)")
	}
}

func typeDrawingColorField(t *testing.T, tt *ui.Tester, label, text string) {
	t.Helper()
	r, ok := tt.Find(label)
	if !ok {
		t.Fatalf("no color field %q", label)
	}
	tt.ClickAt(testPoint(r.X+min(20, r.W/4), r.Y+r.H/2))
	tt.Frame()
	press(tt, ui.Cmd, ui.KeyA)
	tt.Type(text)
	tt.Frame()
	tt.Frame()
}

func TestDrawingColorPalette(t *testing.T) {
	for _, locale := range []string{"zh-CN", "en"} {
		for _, dark := range []bool{false, true} {
			name := locale + map[bool]string{false: "-light", true: "-dark"}[dark]
			t.Run(name, func(t *testing.T) {
				lang.Set(locale)
				t.Cleanup(func() { lang.Set("") })
				a, tt := drawingColorApp(t, dark)
				openDrawingColors(t, tt, lang.T("画线颜色"))
				rows, cols := map[int]int{}, map[int]int{}
				swatches := map[string]bool{}
				for _, text := range tt.Texts() {
					if len(text) != 7 || text[0] != '#' {
						continue
					}
					if _, err := strconv.ParseUint(text[1:], 16, 24); err != nil {
						continue
					}
					if text != strings.ToUpper(text) {
						t.Errorf("noncanonical swatch label %q", text)
					}
					if swatches[text] {
						t.Fatalf("duplicate preset %s", text)
					}
					swatches[text] = true
					r, ok := tt.Find(text)
					if !ok || r.W <= 0 || r.H <= 0 || r.X < 0 || r.Y < 0 || r.X+r.W > 1320 || r.Y+r.H > 820 {
						t.Fatalf("preset %s is not visible inside the window: %+v", text, r)
					}
					rows[int(math.Round(float64(r.Y+r.H/2)))]++
					cols[int(math.Round(float64(r.X+r.W/2)))]++
				}
				if len(swatches) != 80 || len(rows) != 8 || len(cols) != 10 {
					t.Fatalf("palette has %d presets, %d rows and %d columns; want 80, 8 and 10", len(swatches), len(rows), len(cols))
				}
				for y, n := range rows {
					if n != 10 {
						t.Errorf("row at %d has %d swatches, want 10", y, n)
					}
				}
				for x, n := range cols {
					if n != 8 {
						t.Errorf("column at %d has %d swatches, want 8", x, n)
					}
				}
				for _, label := range []string{"不透明度", "不透明度百分比", "自定义颜色"} {
					if _, ok := tt.Find(lang.T(label)); !ok {
						t.Errorf("palette has no %s", label)
					}
				}
				if !tt.Checked("#2962FF") {
					t.Fatal("current blue has no selection ring at partial opacity")
				}
				previous := "#2962FF"
				for _, label := range []string{"#F23645", "#2962FF", "#000000", "#FFFFFF"} {
					click(t, tt, label)
					want := hx(label + "80")
					if got := drawings(a)[0].Color; got != want {
						t.Fatalf("picked %s: color %+v, want %+v with alpha preserved", label, got, want)
					}
					if !tt.Checked(label) || tt.Checked(previous) {
						t.Fatalf("selection ring did not move from %s to %s", previous, label)
					}
					if _, ok := tt.Find(lang.T("不透明度百分比")); !ok {
						t.Fatal("selecting a swatch closed the palette")
					}
					previous = label
				}
				if locale == "en" {
					for _, text := range tt.Texts() {
						if han(text) {
							t.Errorf("English palette shows Chinese: %q", text)
						}
					}
				}
				shot(t, tt, "drawing-color-"+name)
				press(tt, 0, ui.KeyEscape)
				if _, ok := tt.Find("#F23645"); ok {
					t.Fatal("Escape left the palette open")
				}
				openDrawingColors(t, tt, lang.T("画线颜色"))
				tt.ClickAt(testPoint(1100, 740))
				tt.Frame()
				tt.Frame()
				if _, ok := tt.Find("#F23645"); ok {
					t.Fatal("outside click left the palette open")
				}
				if drawings(a)[0].Color != hx("#ffffff80") {
					t.Fatal("dismissing the palette discarded the chosen color")
				}
			})
		}
	}
}

func TestDrawingColorOpacity(t *testing.T) {
	a, tt := drawingColorApp(t, true)
	openDrawingColors(t, tt, lang.T("画线颜色"))
	percent := lang.T("不透明度百分比")
	for _, tc := range []struct {
		text string
		a    uint8
	}{
		{"0", 0}, {"100", 255}, {"37.6", 97}, {"37", 94}, {"-1", 94}, {"101", 94},
	} {
		typeDrawingColorField(t, tt, percent, tc.text)
		if got := drawings(a)[0].Color; got.R != 0x29 || got.G != 0x62 || got.B != 0xff || got.A != tc.a {
			t.Fatalf("typed opacity %s: color %+v, want blue with alpha %d", tc.text, got, tc.a)
		}
		if _, ok := tt.Find("#F23645"); !ok {
			t.Fatal("editing opacity closed the palette")
		}
	}
	click(t, tt, lang.T("不透明度"))
	for _, tc := range []struct {
		key ui.Key
		a   uint8
	}{{ui.KeyHome, 0}, {ui.KeyEnd, 255}} {
		press(tt, 0, tc.key)
		if got := drawings(a)[0].Color.A; got != tc.a {
			t.Fatalf("opacity slider key %v: alpha %d, want %d", tc.key, got, tc.a)
		}
		if _, ok := tt.Find("#F23645"); !ok {
			t.Fatal("using the opacity slider closed the palette")
		}
	}
	typeDrawingColorField(t, tt, percent, "37")
	click(t, tt, "#F23645")
	want := hx("#f236455e")
	if got := drawings(a)[0].Color; got != want {
		t.Fatalf("swatch after opacity edit: %+v, want %+v", got, want)
	}
	press(tt, 0, ui.KeyEscape)
	if got := loadSettings(a.file).Drawings[a.symbol][0].Color; got != want {
		t.Fatalf("saved opacity: %+v, want %+v", got, want)
	}
	openDrawingColors(t, tt, lang.T("画线颜色"))
	if !tt.Checked("#F23645") || drawings(a)[0].Color != want {
		t.Fatal("reopening the palette lost the color or opacity")
	}
}

func TestDrawingColorTransparentBlack(t *testing.T) {
	a, tt := drawingColorApp(t, true)
	openDrawingColors(t, tt, lang.T("画线颜色"))
	click(t, tt, "#000000")
	typeDrawingColorField(t, tt, lang.T("不透明度百分比"), "0")
	want := hx("#00000000")
	if got := drawings(a)[0].Color; got != want || drawColor(&drawings(a)[0], paletteFor(true)) != want.or(paletteFor(true).accent) {
		t.Fatalf("transparent black was treated as an unset color: %+v", got)
	}
	press(tt, 0, ui.KeyEscape)
	if got := loadSettings(a.file).Drawings[a.symbol][0].Color; got != want || !got.set() {
		t.Fatalf("saved transparent black = %+v, want %+v", got, want)
	}
	openDrawingColors(t, tt, lang.T("画线颜色"))
	if !tt.Checked("#000000") {
		t.Fatal("transparent black lost its selected swatch")
	}
	typeDrawingColorField(t, tt, lang.T("不透明度百分比"), "100")
	if got := drawings(a)[0].Color; got != hx("#000000") {
		t.Fatalf("restoring black to 100%% opacity = %+v", got)
	}
}

func TestDrawingColorUndoRedoThenEdit(t *testing.T) {
	a, tt := drawingColorApp(t, true)
	openDrawingColors(t, tt, lang.T("画线颜色"))
	click(t, tt, "#F23645")
	press(tt, 0, ui.KeyEscape)
	click(t, tt, lang.T("撤销画线"))
	if got := drawings(a)[0].Color; got != hx("#2962ff80") {
		t.Fatalf("undo color: %+v", got)
	}
	click(t, tt, lang.T("重做画线"))
	if got := drawings(a)[0].Color; got != hx("#f2364580") {
		t.Fatalf("redo color: %+v", got)
	}
	openDrawingColors(t, tt, lang.T("画线颜色"))
	click(t, tt, "#000000")
	if got := drawings(a)[0].Color; got != hx("#00000080") {
		t.Fatalf("edit after redo did not change the actual drawing: %+v", got)
	}
	press(tt, 0, ui.KeyEscape)
	if got := loadSettings(a.file).Drawings[a.symbol][0].Color; got != hx("#00000080") {
		t.Fatalf("edit after redo was not persisted: %+v", got)
	}
	click(t, tt, lang.T("撤销画线"))
	if got := drawings(a)[0].Color; got != hx("#f2364580") {
		t.Fatalf("undo edit after redo: %+v", got)
	}
	openDrawingColors(t, tt, lang.T("画线颜色"))
	click(t, tt, "#FFFFFF")
	press(tt, 0, ui.KeyEscape)
	click(t, tt, lang.T("重做画线"))
	if got := drawings(a)[0].Color; got != hx("#ffffff80") {
		t.Fatalf("editing after undo did not replace the redo history: %+v", got)
	}
}

func TestDrawingColorCustomPersistence(t *testing.T) {
	lang.Set("en")
	t.Cleanup(func() { lang.Set("") })
	a, tt := drawingColorApp(t, false)
	tt.SetLocale("en-US")
	openDrawingColors(t, tt, lang.T("画线颜色"))
	if _, ok := tt.Find("Hex"); ok {
		t.Fatal("custom editor is expanded before pressing plus")
	}
	click(t, tt, lang.T("自定义颜色"))
	if _, ok := tt.Find(lang.T("自定义颜色")); !ok {
		t.Fatal("custom color picker has no label")
	}
	typeDrawingColorField(t, tt, "Hex", "#123456")
	shot(t, tt, "drawing-color-custom-en-light")
	for _, text := range tt.Texts() {
		if han(text) {
			t.Errorf("English custom editor shows Chinese: %q", text)
		}
	}
	click(t, tt, lang.T("添加颜色"))
	if _, ok := tt.Find("Hex"); ok {
		t.Fatal("adding a color left the custom editor open")
	}
	if _, ok := tt.Find(lang.T("添加颜色")); ok {
		t.Fatal("adding a color left its add button visible")
	}
	if _, ok := tt.Find("#123456"); !ok || !tt.Checked("#123456") {
		t.Fatal("added color is not selected in the still-open palette")
	}
	if _, ok := tt.Find("#F23645"); !ok {
		t.Fatal("adding a custom color closed the outer palette")
	}
	if got := drawings(a)[0].Color; got.R != 0x12 || got.G != 0x34 || got.B != 0x56 {
		t.Fatalf("custom color did not update the drawing: %+v", got)
	}
	for _, text := range tt.Texts() {
		if han(text) {
			t.Errorf("English custom palette shows Chinese: %q", text)
		}
	}
	loaded := loadSettings(a.file)
	data, err := json.Marshal(loaded)
	if err != nil {
		t.Fatal(err)
	}
	var saved struct{ DrawColors []hexColor }
	if err := json.Unmarshal(data, &saved); err != nil {
		t.Fatal(err)
	}
	if len(saved.DrawColors) != 1 || saved.DrawColors[0] != hx("#123456") {
		t.Fatalf("saved custom colors: %+v", saved.DrawColors)
	}
	file := filepath.Join(t.TempDir(), "round-trip.json")
	if err := saveSettings(file, loaded); err != nil {
		t.Fatal(err)
	}
	b := testAppFrom(loadSettings(file))
	b.file, b.sel = file, 1
	back := newTester(b, false)
	t.Cleanup(back.Close)
	openDrawingColors(t, back, lang.T("画线颜色"))
	click(t, back, "#123456")
	got := drawings(b)[0].Color
	if got.R != 0x12 || got.G != 0x34 || got.B != 0x56 {
		t.Fatalf("reloaded custom swatch did not color the drawing: %+v", got)
	}
}

func TestDrawingColorDialogCancel(t *testing.T) {
	a, tt := drawingColorApp(t, true)
	before := drawings(a)[0].Color
	click(t, tt, lang.T("画线设置"))
	openDrawingColors(t, tt, lang.F("%s颜色", lang.T("线条")))
	click(t, tt, "#F23645")
	typeDrawingColorField(t, tt, lang.T("不透明度百分比"), "26")
	if got := drawings(a)[0].Color; got != hx("#f2364542") {
		t.Fatalf("dialog color did not preview live: %+v", got)
	}
	press(tt, 0, ui.KeyEscape)
	if _, ok := tt.Find(lang.T("取消")); !ok {
		t.Fatal("closing the palette also closed the drawing dialog")
	}
	click(t, tt, lang.T("取消"))
	if got := drawings(a)[0].Color; got != before {
		t.Fatalf("dialog cancellation kept preview color: %+v, want %+v", got, before)
	}
	if got := loadSettings(a.file).Drawings[a.symbol][0].Color; got != before {
		t.Fatalf("dialog cancellation persisted preview color: %+v", got)
	}
	openDrawingColors(t, tt, lang.T("画线颜色"))
	click(t, tt, "#000000")
	if got := drawings(a)[0].Color; got != hx("#00000080") {
		t.Fatalf("edit after cancellation did not change the actual drawing: %+v", got)
	}
}

func TestDrawingColorCustomKeepsDialogPreviewUnsaved(t *testing.T) {
	lang.Set("en")
	t.Cleanup(func() { lang.Set("") })
	a, tt := drawingColorApp(t, false)
	tt.SetLocale("en-US")
	a.save()
	before := drawings(a)[0].Color
	click(t, tt, lang.T("画线设置"))
	openDrawingColors(t, tt, lang.F("%s颜色", lang.T("线条")))
	click(t, tt, lang.T("自定义颜色"))
	typeDrawingColorField(t, tt, "Hex", "#123456")
	click(t, tt, lang.T("添加颜色"))
	if got := drawings(a)[0].Color; got != hx("#123456") {
		t.Fatalf("custom color was not previewed: %+v", got)
	}
	saved := loadSettings(a.file)
	if got := saved.Drawings[a.symbol][0].Color; got != before {
		t.Fatalf("adding a custom color persisted unconfirmed preview %+v, want %+v", got, before)
	}
	if len(saved.DrawColors) != 1 || saved.DrawColors[0] != hx("#123456") {
		t.Fatalf("custom palette was not persisted: %+v", saved.DrawColors)
	}
	press(tt, 0, ui.KeyEscape)
	click(t, tt, lang.T("确认"))
	if got := loadSettings(a.file).Drawings[a.symbol][0].Color; got != hx("#123456") {
		t.Fatalf("confirm did not persist the custom color: %+v", got)
	}
}

func TestDrawingColorPen(t *testing.T) {
	for _, dark := range []bool{false, true} {
		t.Run(map[bool]string{false: "light", true: "dark"}[dark], func(t *testing.T) {
			a := testApp()
			a.file = filepath.Join(t.TempDir(), "settings.json")
			a.set.Drawings = map[string][]drawing{a.symbol: {{ID: 1, Kind: "hline", Width: 2, Color: hx("#F23645"), Pts: []point{{T: a.bars[len(a.bars)-20].T, P: 80000}}}}}
			a.sel = 1
			tt := newTester(a, dark)
			t.Cleanup(tt.Close)
			r, ok := tt.Find(lang.T("画线颜色"))
			if !ok {
				t.Fatal("missing pen color trigger")
			}
			upper := ui.Rect{X: r.X, Y: r.Y, W: r.W, H: r.H - 7}
			stripe := ui.Rect{X: r.X, Y: r.Y + r.H - 7, W: r.W, H: 7}
			if inkIn(tt, upper, paletteFor(dark).text) < 8 {
				t.Fatal("no pen icon above color underline")
			}
			count := func(box ui.Rect, hex string) int {
				return countPixels(tt.Image(), box, func(p color.RGBA) bool { return near8(p, s.Hex(hex), 20) })
			}
			if count(upper, "#F23645") > 0 || count(stripe, "#F23645") < 40 {
				t.Fatal("color trigger must show a narrow underline below the pen")
			}
			openDrawingColors(t, tt, lang.T("画线颜色"))
			click(t, tt, "#2962FF")
			if count(stripe, "#2962FF") < 40 || a.selected().Color != hx("#2962FF") {
				t.Fatal("pen underline did not follow palette selection")
			}
			shot(t, tt, "drawing-color-pen-"+map[bool]string{false: "light", true: "dark"}[dark])
		})
	}
}

func TestDrawingColorCustomCancelPreservesInheritance(t *testing.T) {
	a, tt := drawingColorApp(t, true)
	a.selected().Color = hexColor{}
	a.publishUI()
	tt.Frame()
	click(t, tt, lang.T("画线设置"))
	openDrawingColors(t, tt, lang.F("%s颜色", lang.T("线条")))
	click(t, tt, lang.T("自定义颜色"))
	typeDrawingColorField(t, tt, "Hex", "#123456")
	click(t, tt, lang.T("取消"))
	if a.selected().Color.set() {
		t.Fatal("canceling the custom editor replaced the inherited drawing color")
	}
}

func TestDrawingColorDialogResetRefreshesPalette(t *testing.T) {
	a, tt := drawingColorApp(t, true)
	click(t, tt, lang.T("画线设置"))
	label := lang.F("%s颜色", lang.T("线条"))
	openDrawingColors(t, tt, label)
	click(t, tt, "#F23645")
	press(tt, 0, ui.KeyEscape)
	click(t, tt, lang.T("恢复默认"))
	openDrawingColors(t, tt, label)
	if !tt.Checked("#2962FF") {
		t.Fatal("reset left the previous drawing color selected")
	}
	typeDrawingColorField(t, tt, lang.T("不透明度百分比"), "37")
	if a.selected().Color != hx("#2962ff5e") {
		t.Fatalf("opacity after reset used stale drawing color: %+v", a.selected().Color)
	}
}
