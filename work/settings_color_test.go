package main

import (
	"image"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"candle/lang"
	"candle/pine"
)

func settingsColorSquare(t *testing.T, tt *ui.Tester, label string) {
	t.Helper()
	entry, ok := tt.AccessByRole(ui.RoleButton, label)
	r := entry.Bounds
	if !ok || r.W != 28 || r.H != 28 {
		t.Errorf("color entry %q = %+v, want a visible 28x28 square", label, r)
	}
}

func TestSettingsColorEntries(t *testing.T) {
	type colorEntry struct {
		label string
		color func(*style) *hexColor
	}
	pages := []struct {
		name    string
		entries []colorEntry
	}{
		{"K线", []colorEntry{
			{"实体上涨颜色", func(st *style) *hexColor { return &st.Up }},
			{"实体下跌颜色", func(st *style) *hexColor { return &st.Down }},
			{"边框上涨颜色", func(st *style) *hexColor { return &st.BorderUp }},
			{"边框下跌颜色", func(st *style) *hexColor { return &st.BorderDown }},
			{"影线上涨颜色", func(st *style) *hexColor { return &st.WickUp }},
			{"影线下跌颜色", func(st *style) *hexColor { return &st.WickDown }},
			{"折线", func(st *style) *hexColor { return &st.Line }},
			{"文字上涨颜色", func(st *style) *hexColor { return &st.InkUp }},
			{"文字下跌颜色", func(st *style) *hexColor { return &st.InkDown }},
		}},
		{"图表", []colorEntry{
			{"背景", func(st *style) *hexColor { return &st.Background }},
			{"垂直网格线颜色", func(st *style) *hexColor { return &st.VertColor }},
			{"水平网格线颜色", func(st *style) *hexColor { return &st.HorzColor }},
			{"分隔线颜色", func(st *style) *hexColor { return &st.BreakColor }},
			{"十字光标颜色", func(st *style) *hexColor { return &st.Cross }},
		}},
		{"坐标", []colorEntry{
			{"坐标文字颜色", func(st *style) *hexColor { return &st.TextColor }},
		}},
	}
	for _, locale := range []string{"zh-CN", "en"} {
		for _, dark := range []bool{false, true} {
			for _, page := range pages {
				t.Run(locale+map[bool]string{false: "-light-", true: "-dark-"}[dark]+page.name, func(t *testing.T) {
					lang.Set(locale)
					t.Cleanup(func() { lang.Set("") })
					a := testApp()
					a.set.Chart.Ink = "custom"
					a.openSettingsPage(page.name)
					before := a.set.Chart
					tt := newTester(a, dark)
					t.Cleanup(tt.Close)
					for _, entry := range page.entries {
						label := lang.T(entry.label)
						for _, direction := range []string{"上涨", "下跌"} {
							if base, ok := strings.CutSuffix(entry.label, direction+"颜色"); ok {
								label = lang.F("%s%s颜色", lang.T(base), lang.T(direction))
							}
						}
						settingsColorSquare(t, tt, label)
						openDrawingColors(t, tt, label)
						if entry.label == page.entries[0].label {
							shot(t, tt, "settings-color-"+t.Name()[len("TestSettingsColorEntries/"):])
						}
						for _, row := range drawingSwatches {
							for _, hex := range row {
								r, ok := tt.Find(hex)
								if !ok || r.W != 22 || r.H != 22 || r.X < 0 || r.Y < 0 || r.X+r.W > 1320 || r.Y+r.H > 820 {
									t.Fatalf("%s preset %s not visible: %+v", label, hex, r)
								}
							}
						}
						click(t, tt, "#2962FF")
						click(t, tt, "#F23645")
						typeDrawingColorField(t, tt, lang.T("不透明度百分比"), "37")
						if got := *entry.color(&a.set.Chart); got != hx("#f236455e") || !tt.Checked("#F23645") {
							t.Fatalf("%s preview = %+v, want red at 37%%", label, got)
						}
						if locale == "en" {
							for _, text := range tt.Texts() {
								if han(text) {
									t.Errorf("English settings palette shows Chinese: %q", text)
								}
							}
						}
						press(tt, 0, ui.KeyEscape)
						if !a.dialog {
							t.Fatal("closing palette closed settings")
						}
					}
					click(t, tt, lang.T("取消"))
					if a.set.Chart != before {
						t.Fatal("cancel kept color previews")
					}
				})
			}
		}
	}
}

func TestSettingsColorCustomCancelAndSave(t *testing.T) {
	lang.Set("en")
	t.Cleanup(func() { lang.Set("") })
	a, tt := drawingColorApp(t, true)
	a.save()
	before := a.set.Chart
	openSettings := func() {
		a.openSettingsPage("K线")
		tt.Frame()
		tt.Frame()
		openDrawingColors(t, tt, lang.T("折线"))
	}
	openSettings()
	click(t, tt, "#F23645")
	click(t, tt, lang.T("自定义颜色"))
	typeDrawingColorField(t, tt, "Hex", "#123456")
	click(t, tt, lang.T("取消"))
	if a.set.Chart.Line != hx("#f23645") || len(a.set.DrawColors) != 0 {
		t.Fatal("canceling custom color did not restore the prior selection")
	}
	click(t, tt, lang.T("自定义颜色"))
	typeDrawingColorField(t, tt, "Hex", "#123456")
	click(t, tt, lang.T("添加颜色"))
	if a.set.Chart.Line != hx("#123456") {
		t.Fatal("custom color did not preview")
	}
	saved := loadSettings(a.file)
	if saved.Chart != before || len(saved.DrawColors) != 1 || saved.DrawColors[0] != hx("#123456") {
		t.Fatal("adding a shared color saved unconfirmed settings or lost the custom color")
	}
	press(tt, 0, ui.KeyEscape)
	click(t, tt, lang.T("取消"))
	if a.set.Chart != before {
		t.Fatal("settings cancellation kept custom preview")
	}
	openDrawingColors(t, tt, lang.T("画线颜色"))
	if _, ok := tt.Find("#123456"); !ok {
		t.Fatal("settings custom color not shared with drawing palette")
	}
	press(tt, 0, ui.KeyEscape)
	openSettings()
	click(t, tt, "#123456")
	typeDrawingColorField(t, tt, lang.T("不透明度百分比"), "37")
	press(tt, 0, ui.KeyEscape)
	click(t, tt, lang.T("确认"))
	if got := loadSettings(a.file).Chart.Line; got != hx("#1234565e") {
		t.Fatalf("saved color = %+v", got)
	}
	openSettings()
	if !tt.Checked("#123456") {
		t.Fatal("reopening lost the saved custom selection")
	}
	press(tt, 0, ui.KeyEscape)
	label := lang.T("折线")
	openDrawingColors(t, tt, label)
	typeDrawingColorField(t, tt, lang.T("不透明度百分比"), "100")
	click(t, tt, "#F23645")
	press(tt, 0, ui.KeyEscape)
	r, _ := tt.Find(label)
	img := tt.Image()
	bounds := image.Rectangle{}
	for y := int(r.Y); y < int(r.Y+r.H); y++ {
		for x := int(r.X); x < int(r.X+r.W); x++ {
			c := img.RGBAAt(x, y)
			if c.R == 0xf2 && c.G == 0x36 && c.B == 0x45 {
				bounds = bounds.Union(image.Rect(x, y, x+1, y+1))
			}
		}
	}
	if bounds.Dx() != 20 || bounds.Dy() != 20 {
		t.Fatalf("inner color chip = %v, want 20x20", bounds)
	}
	click(t, tt, lang.T("取消"))
}

func TestSettingsColorIndicatorEntries(t *testing.T) {
	kind := indKind{key: "test-settings-colors", short: "Colors", name: "Colors", calc: calcMA,
		params: []paramDef{{name: "Tint", kind: paramColor, def: pine.Pack(41, 98, 255, 255)}},
		plots:  []plotDef{line("Line", "#2962ff"), {name: "Bars", color: barUp, down: barDown, style: plotHist}},
	}
	original := indKinds
	indKinds = append(indKinds, kind)
	t.Cleanup(func() { indKinds = original; lang.Set("") })
	lang.Set("en")
	a := withIndicators(kind.key)
	a.file = filepath.Join(t.TempDir(), "settings.json")
	a.openIndicator(a.indicators[0].ID)
	tt := newTester(a, false)
	t.Cleanup(tt.Close)
	settingsColorSquare(t, tt, "Colors Tint")
	openDrawingColors(t, tt, "Colors Tint")
	click(t, tt, "#F23645")
	press(tt, 0, ui.KeyEscape)
	click(t, tt, "Style")
	for _, label := range []string{lang.F("%s线色", "Line"), lang.F("%s%s颜色", "Bars", lang.T("零轴上方")), lang.F("%s%s颜色", "Bars", lang.T("零轴下方"))} {
		settingsColorSquare(t, tt, label)
		openDrawingColors(t, tt, label)
		click(t, tt, "#F23645")
		press(tt, 0, ui.KeyEscape)
	}
	ind := &a.indicators[0]
	if ind.Params[0] != pine.Pack(242, 54, 69, 255) || ind.Colors[0] != hx("#f23645") || ind.Colors[1] != hx("#f23645") || ind.Downs[1] != hx("#f23645") {
		t.Fatalf("indicator entries did not preview their colors: %+v", ind)
	}
	click(t, tt, lang.T("取消"))
	if a.indicators[0].Params[0] != kind.params[0].def || a.indicators[0].Colors[0].set() {
		t.Fatal("indicator cancel kept preview")
	}
}

func TestSettingsColorPresetsRefreshEntries(t *testing.T) {
	lang.Set("zh-CN")
	t.Cleanup(func() { lang.Set("") })
	a := testApp()
	a.openSettingsPage("K线")
	tt := newTester(a, true)
	t.Cleanup(tt.Close)
	for _, tc := range []struct{ preset, color string }{
		{"白涨黑跌", "#FFFFFF"}, {"红涨绿跌", "#EF5350"}, {"绿涨红跌", "#26A69A"},
	} {
		click(t, tt, tc.preset)
		openDrawingColors(t, tt, lang.F("%s%s颜色", lang.T("实体"), lang.T("上涨")))
		if tc.color == "#FFFFFF" && !tt.Checked(tc.color) {
			t.Fatalf("preset %s did not refresh its color entry", tc.preset)
		}
		if got := a.set.Chart.Up.or(paletteFor(true).up); drawingColorHex(got) != tc.color {
			t.Fatalf("preset %s color = %s, want %s", tc.preset, drawingColorHex(got), tc.color)
		}
		press(tt, 0, ui.KeyEscape)
	}
}

func TestSettingsColorInheritedEntriesStayCurrent(t *testing.T) {
	lang.Set("zh-CN")
	t.Cleanup(func() { lang.Set("") })
	a := testApp()
	a.openSettingsPage("K线")
	tt := newTester(a, true)
	t.Cleanup(tt.Close)
	label := func(name string) string { return lang.F("%s%s颜色", lang.T(name), lang.T("上涨")) }
	openDrawingColors(t, tt, label("实体"))
	click(t, tt, "#F23645")
	press(tt, 0, ui.KeyEscape)
	for _, name := range []string{"边框", "影线"} {
		openDrawingColors(t, tt, label(name))
		if !tt.Checked("#F23645") {
			t.Fatalf("%s picker retained the old inherited color", name)
		}
		typeDrawingColorField(t, tt, lang.T("不透明度百分比"), "37")
		press(tt, 0, ui.KeyEscape)
	}
	if a.set.Chart.BorderUp != hx("#f236455e") || a.set.Chart.WickUp != hx("#f236455e") {
		t.Fatal("editing inherited opacity used an old color")
	}
	openDrawingColors(t, tt, label("实体"))
	click(t, tt, "#000000")
	press(tt, 0, ui.KeyEscape)
	openDrawingColors(t, tt, label("边框"))
	if !tt.Checked("#F23645") {
		t.Fatal("explicit border color kept following the body")
	}
}

func TestSettingsColorCustomCancelPreservesInheritance(t *testing.T) {
	lang.Set("zh-CN")
	t.Cleanup(func() { lang.Set("") })
	a := testApp()
	a.openSettingsPage("K线")
	tt := newTester(a, true)
	t.Cleanup(tt.Close)
	openDrawingColors(t, tt, "实体上涨颜色")
	click(t, tt, "#F23645")
	press(tt, 0, ui.KeyEscape)
	openDrawingColors(t, tt, "边框上涨颜色")
	click(t, tt, lang.T("自定义颜色"))
	typeDrawingColorField(t, tt, "Hex", "#123456")
	click(t, tt, lang.T("取消"))
	if a.set.Chart.BorderUp.set() || !tt.Checked("#F23645") {
		t.Fatal("canceling custom color lost the inherited border color")
	}
	press(tt, 0, ui.KeyEscape)
	openDrawingColors(t, tt, "实体上涨颜色")
	click(t, tt, "#000000")
	press(tt, 0, ui.KeyEscape)
	openDrawingColors(t, tt, "边框上涨颜色")
	if !tt.Checked("#000000") {
		t.Fatal("canceling custom color stopped the border following the body")
	}
}

func TestSettingsColorResetRefreshesEntries(t *testing.T) {
	a := testApp()
	a.openSettingsPage("K线")
	tt := newTester(a, true)
	t.Cleanup(tt.Close)
	openDrawingColors(t, tt, lang.T("折线"))
	click(t, tt, "#F23645")
	typeDrawingColorField(t, tt, lang.T("不透明度百分比"), "37")
	press(tt, 0, ui.KeyEscape)
	click(t, tt, lang.T("恢复默认"))
	openDrawingColors(t, tt, lang.T("折线"))
	if !tt.Checked("#2962FF") || a.set.Chart.Line.set() {
		t.Fatal("reset did not restore the inherited line color")
	}
	typeDrawingColorField(t, tt, lang.T("不透明度百分比"), "37")
	if a.set.Chart.Line != hx("#2962ff5e") {
		t.Fatalf("opacity after reset used stale color: %+v", a.set.Chart.Line)
	}
}

func TestSettingsColorThemeRefreshesOpenDialog(t *testing.T) {
	a := testApp()
	a.openSettingsPage("图表")
	tt := newTester(a, true)
	t.Cleanup(tt.Close)
	for _, dark := range []bool{false, true, false} {
		tt.SetDark(dark)
		tt.Frame()
		tt.Frame()
		openDrawingColors(t, tt, lang.T("背景"))
		click(t, tt, lang.T("自定义颜色"))
		click(t, tt, lang.T("取消"))
		if a.set.Chart.Background.set() {
			t.Fatal("canceling the custom editor replaced inherited background")
		}
		typeDrawingColorField(t, tt, lang.T("不透明度百分比"), "37")
		want := hexColor(paletteFor(dark).bg.Alpha(0.37))
		if a.set.Chart.Background != want {
			t.Fatalf("theme %t opacity used stale background: got %+v want %+v", dark, a.set.Chart.Background, want)
		}
		press(tt, 0, ui.KeyEscape)
		click(t, tt, lang.T("恢复默认"))
	}
}

func TestSettingsColorIndicatorCustomKeepsPreviewUnsaved(t *testing.T) {
	a := withIndicators("ma")
	a.setLayout("2h")
	rsi, _ := kindOf("rsi")
	otherChart := newIndicator(rsi, 1, nil)
	otherChart.Params[0], otherChart.Colors[0] = 17, hx("#E91E63")
	a.cells[1].indicators = []indicator{cloneIndicator(otherChart)}
	a.addTab(a.tabShown())
	otherTab := newIndicator(rsi, 1, nil)
	otherTab.Params[0], otherTab.Colors[0] = 23, hx("#ABCDEF")
	a.indicators = []indicator{cloneIndicator(otherTab)}
	a.showTab(0)
	before := cloneIndicator(a.indicators[0])
	a.file = filepath.Join(t.TempDir(), "settings.json")
	a.save()
	a.openIndicator(a.indicators[0].ID)
	tt := newTester(a, false)
	t.Cleanup(tt.Close)
	click(t, tt, "样式")
	openDrawingColors(t, tt, lang.F("%s线色", "MA"))
	click(t, tt, lang.T("自定义颜色"))
	typeDrawingColorField(t, tt, "Hex", "#123456")
	click(t, tt, lang.T("添加颜色"))
	saved := loadSettings(a.file)
	if !reflect.DeepEqual(saved.Charts[0].Indicators[0], before) || !reflect.DeepEqual(saved.Tabs[0].Charts[0].Indicators[0], before) {
		t.Fatal("adding a shared color saved the unconfirmed indicator preview")
	}
	if !reflect.DeepEqual(saved.Charts[1].Indicators[0], otherChart) || !reflect.DeepEqual(saved.Tabs[1].Charts[0].Indicators[0], otherTab) {
		t.Fatal("saving a shared color changed another chart with the same indicator ID")
	}
	if len(saved.DrawColors) != 1 || saved.DrawColors[0] != hx("#123456") || a.indicators[0].Colors[0] != hx("#123456") {
		t.Fatal("custom color did not persist separately from its preview")
	}
	press(tt, 0, ui.KeyEscape)
	click(t, tt, lang.T("取消"))
	saved = loadSettings(a.file)
	if !reflect.DeepEqual(a.indicators[0], before) || !reflect.DeepEqual(saved.Charts[0].Indicators[0], before) ||
		!reflect.DeepEqual(saved.Tabs[0].Charts[0].Indicators[0], before) || !reflect.DeepEqual(saved.Charts[1].Indicators[0], otherChart) ||
		!reflect.DeepEqual(saved.Tabs[1].Charts[0].Indicators[0], otherTab) {
		t.Fatal("cancel changed the edited indicator or another chart with the same ID")
	}
	a.openIndicator(a.indicators[0].ID)
	tt.Frame()
	tt.Frame()
	click(t, tt, "样式")
	openDrawingColors(t, tt, lang.F("%s线色", "MA"))
	click(t, tt, "#123456")
	press(tt, 0, ui.KeyEscape)
	click(t, tt, lang.T("确认"))
	if got := loadSettings(a.file).Charts[0].Indicators[0].Colors[0]; got != hx("#123456") {
		t.Fatalf("confirm lost the indicator preview: %+v", got)
	}
}

func TestSettingsColorIndicatorResetRefreshesPalette(t *testing.T) {
	a := withIndicators("ma")
	a.openIndicator(a.indicators[0].ID)
	tt := newTester(a, true)
	t.Cleanup(tt.Close)
	click(t, tt, "样式")
	label := lang.F("%s线色", "MA")
	openDrawingColors(t, tt, label)
	click(t, tt, "#F23645")
	press(tt, 0, ui.KeyEscape)
	click(t, tt, lang.T("恢复默认"))
	openDrawingColors(t, tt, label)
	if tt.Checked("#F23645") {
		t.Fatal("reset left the previous indicator color selected")
	}
	click(t, tt, "#2962FF")
	typeDrawingColorField(t, tt, lang.T("不透明度百分比"), "37")
	if a.indicators[0].Colors[0] != hx("#2962ff5e") {
		t.Fatal("indicator palette stopped applying after reset")
	}
}
