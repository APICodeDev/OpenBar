package main

import (
	"cmp"
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	mygostyle "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"candle/market"
)

func TestHexColorJSON(t *testing.T) {
	st := defaultStyle()
	st.Up, st.Cross = hexColor(mygostyle.Hex("#f23645")), hexColor(mygostyle.RGBA(17, 34, 51, 0.5))
	data, err := json.Marshal(st)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"Up":"#f23645"`, `"Cross":"#11223380"`, `"Down":""`} {
		if !strings.Contains(string(data), want) {
			t.Fatalf("%s lacks %s", data, want)
		}
	}
	var back style
	if err := json.Unmarshal(data, &back); err != nil {
		t.Fatal(err)
	}
	if back.Up != st.Up || back.Cross.A != 128 || back.Down.set() {
		t.Fatalf("read back %+v %+v %+v", back.Up, back.Cross, back.Down)
	}
}

// A settings file from before the chart settings, or holding a few of them,
// keeps the defaults of the rest.
func TestLoadSettingsKeepsNewDefaults(t *testing.T) {
	dir := t.TempDir()
	old := filepath.Join(dir, "old.json")
	os.WriteFile(old, []byte(`{"Symbol":"ETHUSDT","Interval":"4h","Watch":["ETHUSDT"]}`), 0o644)
	if s := loadSettings(old); s.Chart != defaultStyle() || s.Charts[0].Symbol != "ETHUSDT" {
		t.Fatalf("old file: %+v", s)
	}
	some := filepath.Join(dir, "some.json")
	os.WriteFile(some, []byte(`{"Chart":{"Type":"line","Up":"#ff0000","TextSize":99,"Volume":false}}`), 0o644)
	s := loadSettings(some)
	if s.Chart.Type != "line" || s.Chart.Up.or(mygostyle.Color{}) != mygostyle.Hex("#ff0000") || s.Chart.Volume || !s.Chart.Body || s.Chart.TextSize != defaultStyle().TextSize {
		t.Fatalf("partial file: %+v", s.Chart)
	}
	if s.AutoTrade.SignalMessage != defaultSignalMessage {
		t.Fatalf("old file missing signal message default: %q", s.AutoTrade.SignalMessage)
	}
}

func openSettings(t *testing.T, tt *ui.Tester, page string) {
	t.Helper()
	click(t, tt, "图表设置")
	click(t, tt, page)
}

// What the dialog changes shows at once; 取消 and Escape put it back, 确认 keeps it.
func TestSettingsCancelAndConfirm(t *testing.T) {
	var themes []string
	applyTheme = func(key string) { themes = append(themes, key) }
	t.Cleanup(func() { applyTheme = func(string) {} })
	a := testApp()
	a.set.Chart.Buttons = "never" // its 对数 would shadow the drop-down's
	tt := newTester(a, true)

	openSettings(t, tt, "图表")
	click(t, tt, "水印")
	click(t, tt, "外观")
	click(t, tt, "跟随系统")
	click(t, tt, "深色")
	if !a.set.Chart.Watermark || a.set.Chart.Theme != "dark" || len(themes) != 1 || themes[0] != "dark" {
		t.Fatalf("while editing: watermark %v, theme %q, applied %v", a.set.Chart.Watermark, a.set.Chart.Theme, themes)
	}
	click(t, tt, "取消")
	if a.set.Chart.Watermark || a.set.Chart.Theme != "" || a.dialog || len(themes) != 2 || themes[1] != "" {
		t.Fatalf("after 取消: watermark %v, theme %q, open %v, applied %v", a.set.Chart.Watermark, a.set.Chart.Theme, a.dialog, themes)
	}

	openSettings(t, tt, "图表")
	click(t, tt, "开高低收")
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	tt.Frame()
	if !a.set.Chart.Values || a.dialog || a.editing {
		t.Fatalf("after Escape: values %v, open %v, editing %v", a.set.Chart.Values, a.dialog, a.editing)
	}

	openSettings(t, tt, "坐标")
	a.scale = prices{manual: true, lo: 1, hi: 2}
	click(t, tt, "常规")
	click(t, tt, "对数")
	click(t, tt, "确认")
	if a.set.Chart.Scale != "log" || a.scale.manual || a.dialog {
		t.Fatalf("after 确认: scale %q, prices by hand %v, open %v", a.set.Chart.Scale, a.scale.manual, a.dialog)
	}
}

// 恢复默认 puts every setting back but the theme.
func TestSettingsReset(t *testing.T) {
	a := testApp()
	a.set.Chart.Type, a.set.Chart.Theme, a.set.Chart.Up = "bars", "light", hexColor(mygostyle.Hex("#123456"))
	tt := newTester(a, true)
	openSettings(t, tt, "K线")
	click(t, tt, "恢复默认")
	want := defaultStyle()
	want.Theme = "light"
	if a.set.Chart != want {
		t.Fatalf("after 恢复默认: %+v", a.set.Chart)
	}
}

// The corner switches, by default, show while the pointer is on the price
// axis or on them.
func TestScaleButtonsShowNearTheAxis(t *testing.T) {
	a := testApp()
	tt := newTester(a, true)
	corner := ui.Rect{X: 1320 - watchW - axisW + 3, Y: chartBottom(a) - timeH + 4, W: axisW - 6, H: 20}
	shows := func(x, y float32) bool {
		tt.MoveTo(testPoint(x, y))
		tt.Frame()
		tt.Frame()
		return inkBox(tt.Image(), corner)[1] > 4
	}
	if shows(400, 300) {
		t.Fatal("the switches show with the pointer on the chart")
	}
	if !shows(chartLeft(a)+a.plotW+30, 300) {
		t.Fatal("the switches hide with the pointer on the price axis")
	}
	if !shows(corner.X+corner.W/4, corner.Y+10) {
		t.Fatal("the switches hide with the pointer on them")
	}
	click(t, tt, "对数")
	if a.set.Chart.Scale != "log" {
		t.Fatalf("对数 left the scale %q", a.set.Chart.Scale)
	}
	a.set.Chart.Buttons = "always"
	a.publishUI()
	if !shows(400, 300) {
		t.Fatal("set to show always, the switches hide")
	}
}

func TestChartMenu(t *testing.T) {
	a := testApp()
	tt := newTester(a, true)
	a.view.offset = -100
	choose := func(item string) {
		t.Helper()
		tt.RightClickAt(testPoint(400, 300))
		tt.Frame()
		if err := tt.ChooseMenuItem(item); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		tt.Frame()
	}
	choose("百分比坐标")
	if a.set.Chart.Scale != "percent" {
		t.Fatalf("scale %q", a.set.Chart.Scale)
	}
	choose("重置图表")
	if a.view.offset != a.home() {
		t.Fatalf("offset %v after 重置图表", a.view.offset)
	}
	// The pointer leaves the candles for the menu's lower items before the
	// choice: the alert row must stay, and the items after it keep theirs.
	chooseAway := func(item string) {
		t.Helper()
		tt.RightClickAt(testPoint(400, 300))
		tt.Frame()
		tt.MoveTo(testPoint(50, 50))
		tt.Frame()
		if err := tt.ChooseMenuItem(item); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		tt.Frame()
	}
	chooseAway("设置…")
	if !a.dialog {
		t.Fatal("设置… opened nothing once the pointer left the candles")
	}
	a.closeSettings(false)
	tt.Frame()
	// The price right-clicked comes first, copied as a number.
	var copied string
	a.copyText = func(s string) { copied = s }
	tt.RightClickAt(testPoint(400, 300))
	tt.Frame()
	first := tt.Menu()[0]
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	chooseAway(first)
	if p, ok := strings.CutPrefix(first, "复制价格 "); !ok || copied == "" || copied != strings.ReplaceAll(p, ",", "") {
		t.Fatalf("%q copied %q", first, copied)
	}
	var alert string
	tt.RightClickAt(testPoint(400, 300))
	tt.Frame()
	for _, s := range tt.Menu() {
		if strings.HasSuffix(s, "添加警报…") {
			alert = s
		}
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	chooseAway(alert)
	if !a.alertsOpen || a.af.price == "" || !strings.Contains(strings.ReplaceAll(alert, ",", ""), a.af.price) {
		t.Fatalf("%q: alerts open %v at %q", alert, a.alertsOpen, a.af.price)
	}
	// Off the candles, on the price axis, there is no price to alert at.
	tt.RightClickAt(testPoint(900, 300))
	tt.Frame()
	if m := tt.Menu(); len(m) > 1 && strings.HasSuffix(m[1], "添加警报…") {
		t.Fatalf("price axis menu %v", m)
	}
}

// More room on the right moves the newest bar along while it rests there.
func TestRightBarsFollowsTheNewestBar(t *testing.T) {
	a := testApp()
	tt := newTester(a, true)
	a.set.Chart.RightBars = 20
	a.publishUI()
	tt.Frame()
	if a.view.offset != 20 {
		t.Fatalf("offset %v", a.view.offset)
	}
	a.view.offset = -50
	a.set.Chart.RightBars = 2
	a.publishUI()
	tt.Frame()
	if a.view.offset != -50 {
		t.Fatalf("looking back, the view moved to %v", a.view.offset)
	}
}

// growth is n daily bars rising a hundredfold, for the log scale's pictures.
func growth(n int) []market.Bar {
	bars := fakeBars(n, 86_400_000)
	for i := range bars {
		f := math.Pow(100, float64(i)/float64(n-1)) / 80
		b := &bars[i]
		b.O, b.H, b.L, b.C = b.O*f, b.H*f, b.L*f, b.C*f
	}
	return bars
}

func TestStyleShots(t *testing.T) {
	if os.Getenv("CANDLE_SHOTS") == "" {
		t.Skip("CANDLE_SHOTS names no folder")
	}
	for _, typ := range chartTypes {
		a := testApp()
		a.set.Chart.Type = typ.key
		a.view.spacing = 12
		tt := newTester(a, true)
		shot(t, tt, "type-"+typ.label)
	}
	for _, mode := range []string{"", "log", "percent"} {
		a := testApp()
		a.interval, a.bars = "1d", growth(600)
		a.set.Chart.Scale, a.set.Chart.HighLow, a.scaleMode = mode, true, mode
		a.view.spacing = 1.6
		tt := newTester(a, true)
		tt.MoveTo(testPoint(500, 400))
		tt.Frame()
		tt.Frame()
		shot(t, tt, "scale-"+map[string]string{"": "linear", "log": "log", "percent": "percent"}[mode])
	}
	a := testApp()
	st := &a.set.Chart
	p := paletteFor(false)
	st.Up, st.Down, st.Watermark, st.CrossStyle, st.Clock12 = hexColor(p.down), hexColor(p.up), true, "dotted", true
	st.Values, st.Zone, st.TextSize = false, "America/New_York", 12
	tt := newTester(a, false)
	tt.MoveTo(testPoint(500, 400))
	tt.Frame()
	tt.Frame()
	shot(t, tt, "light-custom")
	tt.SetDark(true)
	click(t, tt, "图表设置")
	for _, pg := range settingsPages {
		click(t, tt, pg.label)
		shot(t, tt, "dialog-"+pg.label)
	}
}

// White rising bodies on a white background, with black borders: what has
// to show takes the border's black, and the last price's label reads.
func TestInkShowsOnTheBackground(t *testing.T) {
	a := testApp()
	st := &a.set.Chart
	st.Up, st.Down, st.BorderUp, st.Background = hexColor(mygostyle.Hex("#ffffff")), hexColor(mygostyle.Hex("#000000")), hexColor(mygostyle.Hex("#000000")), hexColor(mygostyle.Hex("#ffffff"))
	k := paletteFor(false)
	k.up, k.down = st.Up.or(k.up), st.Down.or(k.down)
	up, down := -1, -1
	for i := range a.bars {
		if a.rising(i) && up < 0 {
			up = i
		}
		if !a.rising(i) && down < 0 {
			down = i
		}
	}
	if c := a.inkColor(up, k); luma(c) > 0.2 {
		t.Fatalf("a white bar's ink is %+v on white", c)
	}
	if c := a.inkColor(down, k); c != mygostyle.Hex("#000000") {
		t.Fatalf("a black bar's ink is %+v", c)
	}
	st.BorderUp = hexColor{}
	if c := a.inkColor(up, k); c != k.text {
		t.Fatalf("without a border, a white bar's ink is %+v, want the text's", c)
	}
	st.BorderUp = hexColor(mygostyle.Hex("#000000"))
	if c := k.withInk(st, mygostyle.Hex("#ffffff")).move(1); luma(c) > 0.2 {
		t.Fatalf("a move up reads in %+v on white", c)
	}
	if onColor(mygostyle.Hex("#ffffff")) == mygostyle.Hex("#ffffff") {
		t.Fatal("white text on a white label")
	}
	if os.Getenv("CANDLE_SHOTS") != "" {
		st.Volume = false
		tt := newTester(a, false)
		shot(t, tt, "mono-light")
	}
}

// 白涨黑跌: white rising bodies, black falling ones, edged in the theme's
// text so neither is lost; the labels keep green and red, and the other
// schemes put them back.
func TestMonoColors(t *testing.T) {
	for _, dark := range []bool{false, true} {
		a := testApp()
		tt := newTester(a, dark)
		openSettings(t, tt, "K线")
		click(t, tt, "白涨黑跌")
		st, k := a.set.Chart, themePalette(dark)
		edge := hexColor(k.text)
		if st.Up != hexColor(mygostyle.Hex("#ffffff")) || st.Down != hexColor(mygostyle.Hex("#000000")) ||
			st.BorderUp != edge || st.BorderDown != edge || st.WickUp != edge || st.WickDown != edge {
			t.Fatalf("dark %v: %+v", dark, st)
		}
		if st.Ink != "custom" || st.InkUp != hexColor(k.up) || st.InkDown != hexColor(k.down) {
			t.Fatalf("dark %v: labels %q %v %v", dark, st.Ink, st.InkUp, st.InkDown)
		}
		click(t, tt, "红涨绿跌")
		st = a.set.Chart
		if st.Ink != "" || st.InkUp.set() || st.BorderUp.set() || st.Up != hexColor(k.down) {
			t.Fatalf("dark %v: 红涨绿跌 after: %+v", dark, st)
		}
	}
}

// Candle's folder becomes OpenBar's, once; one OpenBar has already is kept.
func TestAppDirMovesCandles(t *testing.T) {
	base := t.TempDir()
	if got := appDir(base); got != filepath.Join(base, "OpenBar") {
		t.Fatalf("without Candle's: %s", got)
	}
	base = t.TempDir()
	os.MkdirAll(filepath.Join(base, "Candle", "indicators"), 0o755)
	os.WriteFile(filepath.Join(base, "Candle", "settings.json"), []byte(`{"Active":0}`), 0o644)
	os.WriteFile(filepath.Join(base, "Candle", "indicators", "my.pine"), []byte("x"), 0o644)
	for range 2 {
		dir := appDir(base)
		if dir != filepath.Join(base, "OpenBar") {
			t.Fatalf("moved to %s", dir)
		}
		for _, f := range []string{"settings.json", "indicators/my.pine"} {
			if _, err := os.Stat(filepath.Join(dir, f)); err != nil {
				t.Fatalf("%s did not come along: %v", f, err)
			}
		}
		if _, err := os.Stat(filepath.Join(base, "Candle")); err == nil {
			t.Fatal("Candle's folder is still there")
		}
	}
	os.MkdirAll(filepath.Join(base, "Candle"), 0o755)
	if dir := appDir(base); dir != filepath.Join(base, "OpenBar") {
		t.Fatalf("with both: %s", dir)
	}
	if _, err := os.Stat(filepath.Join(base, "Candle")); err != nil {
		t.Fatal("with both, Candle's folder was touched")
	}
}

// ⌘= and ⌘- zoom the whole window a step, ⌘0 back to its size, kept at
// once; the settings' 界面缩放 zooms it while the dialog is open, 取消 puts
// it back and 确认 keeps it.
func TestZoom(t *testing.T) {
	a := testApp()
	a.file = filepath.Join(t.TempDir(), "settings.json")
	tt := newTester(a, false)
	zoomed := func(how string, want float64) {
		t.Helper()
		tt.Frame()
		tt.Frame()
		// Laid out in a window 1/z as wide, shown z times larger.
		if a.uiZoom() != want || math.Abs(float64(a.winW)-1320/want) > 0.5 {
			t.Fatalf("%s: zoom %v, laid out %v wide; want %v, %v", how, a.uiZoom(), a.winW, want, 1320/want)
		}
	}
	saved := func(how string, want float64) {
		t.Helper()
		if z := cmp.Or(loadSettings(a.file).Chart.Zoom, 1); z != want {
			t.Fatalf("%s: saved zoom %v, want %v", how, z, want)
		}
	}
	for _, k := range []struct {
		mods ui.Modifiers
		key  ui.Key
		want float64
	}{{ui.Cmd, ui.KeyEqual, 1.1}, {ui.Cmd, ui.KeyEqual, 1.15}, {ui.Cmd, ui.KeyMinus, 1.1}, {ui.Cmd, ui.Key0, 1}} {
		tt.Key(k.mods, k.key)
		zoomed("a key", k.want)
		saved("a key", k.want)
	}

	openSettings(t, tt, "外观")
	click(t, tt, "100%")
	click(t, tt, "125%")
	zoomed("125% picked", 1.25)
	click(t, tt, "取消")
	zoomed("取消", 1)
	saved("取消", 1)

	openSettings(t, tt, "外观")
	click(t, tt, "100%")
	click(t, tt, "150%")
	click(t, tt, "确认")
	zoomed("确认", 1.5)
	saved("确认", 1.5)
}

// setupApp is a test app set up as a user would be, with a script of its
// own on its chart, saving to a folder of its own.
func setupApp(t *testing.T) *application {
	t.Helper()
	a, dir := customApp(t)
	a.file = filepath.Join(t.TempDir(), "settings.json")
	write(t, filepath.Join(dir, "Mine.pine"), "//@version=6\nindicator(\"Mine\")\nplot(close)\n")
	files, _ := readScripts(dir, nil)
	a.takeScripts(files, true)
	a.addIndicator(kindOfMust(t, "pine:Mine"))
	a.set.Watch = []string{"BTCUSDT", "ETHUSDT"}
	a.set.WatchDecks = []watchDeck{{Name: "波段", Groups: []watchGroup{{Name: "主力", Symbols: []string{"ETHUSDT"}}}}}
	a.set.Workspaces = []workspace{{Name: "早盘", Charts: []chartSettings{{Symbol: "ETHUSDT", Interval: "4h"}}}}
	a.set.Templates = []indTemplate{{Name: "均线", Indicators: []indicator{{ID: 1, Kind: indKinds[0].key}}}}
	a.set.Drawings = map[string][]drawing{"BTCUSDT": {{ID: 7, Kind: "trend", Pts: []point{{T: 1, P: 1}, {T: 2, P: 2}}}}}
	a.set.Alerts = []priceAlert{{ID: 3, Symbol: "BTCUSDT", Price: 90000, Cond: "cross", Note: `{"t":"{{ticker}}"}`,
		NoToast: true, NoDesktop: true, Webhook: "https://example.com/hook", WebhookErr: "HTTP 500", ExpiresAt: 1_900_000_000_000, Active: true}}
	a.set.Notes = map[string][]chartNote{"BTCUSDT": {{ID: 4, Text: "等回踩", CreatedAt: 1}}}
	a.set.TqUser, a.set.TqPass, a.set.LocalAPI = "a-user", "a-secret", true
	return a
}

// syncPageOf opens the settings on their 同步 page.
func syncPageOf(t *testing.T, a *application) *ui.Tester {
	t.Helper()
	tt := newTester(a, true)
	a.openSettings()
	tt.Frame()
	click(t, tt, "同步")
	return tt
}

// The setup exported from one machine is the other's once imported: its
// watchlists, workspaces, templates, drawings, alerts, notes and scripts,
// the chart showing the script; the other keeps its own 快期 login, and a
// backup of what it had.
func TestConfigBundleExportImport(t *testing.T) {
	a := setupApp(t)
	a.set.Oanda = oandaSettings{Token: "a-oanda-token", Account: "001-001-1234567-001"}
	var data []byte
	a.syncer.saveFile = func(name string, d []byte) (string, error) {
		data = d
		return "/exports/" + name, nil
	}
	click(t, syncPageOf(t, a), "导出配置…")
	if data == nil {
		t.Fatal("导出配置… saved nothing")
	}
	if strings.Contains(string(data), "a-secret") || strings.Contains(string(data), "a-user") {
		t.Fatal("the bundle carries the 快期 login")
	}
	if strings.Contains(string(data), "a-oanda-token") || strings.Contains(string(data), a.set.Oanda.Account) {
		t.Fatal("the bundle carries the OANDA token or account")
	}

	b := testApp()
	b.indDir, b.file = t.TempDir(), filepath.Join(t.TempDir(), "settings.json")
	b.set.TqUser, b.set.TqPass = "b-user", "b-secret"
	b.set.Oanda = oandaSettings{Token: "b-oanda-token", Account: "002-002-7654321-002", Live: true}
	b.syncer.openFile = func() ([]byte, error) { return data, nil }
	click(t, syncPageOf(t, b), "导入配置…")
	if b.dialog {
		t.Fatal("the settings dialog stayed open over the setup it no longer shows")
	}
	if !slices.Equal(b.set.Watch, a.set.Watch) || len(b.set.WatchDecks) != 1 || b.set.WatchDecks[0].Groups[0].Symbols[0] != "ETHUSDT" ||
		len(b.set.Workspaces) != 1 || len(b.set.Templates) != 1 || len(b.set.Drawings["BTCUSDT"]) != 1 ||
		len(b.set.Alerts) != 1 || b.set.Alerts[0] != a.set.Alerts[0] || b.set.Notes["BTCUSDT"][0].Text != "等回踩" {
		t.Fatalf("imported %+v", b.set)
	}
	if b.set.TqUser != "b-user" || b.set.TqPass != "b-secret" || b.set.LocalAPI {
		t.Fatal("the import took the other machine's login or local API")
	}
	if b.set.Oanda.Token != "b-oanda-token" || b.set.Oanda.Account != "002-002-7654321-002" || !b.set.Oanda.Live {
		t.Fatalf("the import took the other machine's OANDA account: %+v", b.set.Oanda)
	}
	if _, err := os.Stat(filepath.Join(b.indDir, "Mine.pine")); err != nil {
		t.Fatal("the script did not come along:", err)
	}
	if k, ok := kindOf("pine:Mine"); !ok || k.broken != "" || findInd(b, "pine:Mine") == nil {
		t.Fatalf("the chart does not show the script: %+v", k)
	}
	if got := loadSettings(b.file); !slices.Equal(got.Watch, a.set.Watch) {
		t.Fatalf("the import was not saved: %v", got.Watch)
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(b.file), "OpenBar-backup.json")); err != nil {
		t.Fatal("no backup of the setup replaced:", err)
	}
}

// What is not a bundle this version takes leaves the setup as it was.
func TestConfigBundleRefused(t *testing.T) {
	a := setupApp(t)
	good, _, err := a.bundle(time.Now())
	if err != nil {
		t.Fatal(err)
	}
	var b configBundle
	json.Unmarshal(good, &b)
	remade := func(change func(*configBundle)) []byte {
		c := b
		change(&c)
		data, _ := json.Marshal(c)
		return data
	}
	for name, data := range map[string][]byte{
		"not JSON":    []byte("{oops"),
		"another app": remade(func(c *configBundle) { c.App = "Other" }),
		"newer":       remade(func(c *configBundle) { c.Version = bundleVersion + 1 }),
		"no settings": remade(func(c *configBundle) { c.Settings = nil }),
		"escaping":    remade(func(c *configBundle) { c.Scripts = map[string]string{"../evil.pine": "x"} }),
		"not pine":    remade(func(c *configBundle) { c.Scripts = map[string]string{"run.sh": "x"} }),
	} {
		t.Run(name, func(t *testing.T) {
			c := testApp()
			c.indDir = t.TempDir()
			c.set.Watch = []string{"DOGEUSDT"}
			c.syncer.openFile = func() ([]byte, error) { return data, nil }
			tt := syncPageOf(t, c)
			click(t, tt, "导入配置…")
			if !slices.Equal(c.set.Watch, []string{"DOGEUSDT"}) {
				t.Fatalf("a refused bundle changed the watchlist to %v", c.set.Watch)
			}
			if !slices.ContainsFunc(tt.Texts(), func(s string) bool { return strings.HasPrefix(s, "配置没导入：") }) {
				t.Fatalf("no word of why: %v", tt.Texts())
			}
			if ents, _ := os.ReadDir(filepath.Dir(c.indDir)); len(ents) != 1 {
				t.Fatalf("a refused bundle wrote files: %v", ents)
			}
		})
	}
}

// Two machines choosing one sync folder share their setup: the second
// picks whose to keep, then each takes what the other changes, while the
// user is free, and neither writes the folder for what it has already.
func TestSyncFolder(t *testing.T) {
	before := syncDelay
	syncDelay = 0
	t.Cleanup(func() { syncDelay = before })
	dir := t.TempDir()
	bundle := filepath.Join(dir, bundleFile)
	a := setupApp(t)
	a.spawn = func(f func()) { f() }
	a.syncer.pickDir = func() (string, error) { return dir, nil }
	ta := syncPageOf(t, a)
	click(t, ta, "选择同步文件夹")
	if _, err := os.Stat(bundle); err != nil || a.set.SyncDir != dir || !ta.HasText("上次同步") {
		t.Fatalf("choosing the folder wrote no bundle: %v, dir %q", err, a.set.SyncDir)
	}

	b := testApp()
	b.indDir, b.file = t.TempDir(), filepath.Join(t.TempDir(), "settings.json")
	b.spawn = func(f func()) { f() }
	b.syncer.pickDir = func() (string, error) { return dir, nil }
	tb := syncPageOf(t, b)
	click(t, tb, "选择同步文件夹")
	if b.set.SyncDir != "" || !tb.HasText("用文件夹里的") {
		t.Fatal("a folder holding a setup did not ask whose to keep")
	}
	shot(t, tb, "sync-offer")
	click(t, tb, "用文件夹里的")
	if b.set.SyncDir != dir || !slices.Equal(b.set.Watch, a.set.Watch) || loadSettings(b.file).SyncDir != dir {
		t.Fatalf("took %v through %q", b.set.Watch, b.set.SyncDir)
	}

	a.set.Watch = append(a.set.Watch, "SOLUSDT")
	a.save()
	b.pullSync()
	if !slices.Contains(b.set.Watch, "SOLUSDT") {
		t.Fatalf("the other machine's change did not come: %v", b.set.Watch)
	}
	held, _ := os.ReadFile(bundle)
	b.save()
	a.pullSync()
	a.save()
	if now, _ := os.ReadFile(bundle); string(now) != string(held) {
		t.Fatal("a machine wrote the folder again for the setup it already had")
	}

	a.set.Watch = append(a.set.Watch, "XRPUSDT")
	a.save()
	b.notesOpen = true
	b.pullSync()
	if slices.Contains(b.set.Watch, "XRPUSDT") {
		t.Fatal("the setup changed under an open dialog")
	}
	b.notesOpen = false
	b.pullSync()
	if !slices.Contains(b.set.Watch, "XRPUSDT") {
		t.Fatal("the change waiting for the dialog did not come once it closed")
	}

	a.set.Watch = append(a.set.Watch, "ADAUSDT") // from a machine whose clock is an hour behind
	late, _, _ := a.bundle(b.set.SyncAt.Add(-time.Hour))
	write(t, bundle, string(late))
	b.pullSync()
	if !slices.Contains(b.set.Watch, "ADAUSDT") {
		t.Fatal("a bundle stamped before the last sync, by a clock behind, was not taken")
	}

	os.Remove(bundle)
	b.pullSync()
	if _, err := os.Stat(bundle); err != nil {
		t.Fatal("a bundle gone from the folder was not written again")
	}
}

// A sync folder that is not there, or that cannot be written, says so.
func TestSyncFolderUnusable(t *testing.T) {
	file := filepath.Join(t.TempDir(), "a-file")
	write(t, file, "x")
	cases := map[string]string{filepath.Join(t.TempDir(), "missing"): "找不到文件夹", file: "找不到文件夹"}
	if runtime.GOOS != "windows" && os.Getuid() != 0 {
		locked := t.TempDir()
		os.Chmod(locked, 0o500)
		t.Cleanup(func() { os.Chmod(locked, 0o700) })
		cases[locked] = "这个文件夹写不进去"
	}
	for dir, want := range cases {
		a := testApp()
		a.syncer.pickDir = func() (string, error) { return dir, nil }
		tt := syncPageOf(t, a)
		click(t, tt, "选择同步文件夹")
		if a.set.SyncDir != "" || !slices.ContainsFunc(tt.Texts(), func(s string) bool { return strings.HasPrefix(s, want) }) {
			t.Fatalf("%s: synced %q, said %v", dir, a.set.SyncDir, tt.Texts())
		}
	}
}

// The order confirmations under 启用下单确认 follow it: off, they take no
// clicks. 恢复默认 puts the chart's style back, so it shows on its pages only.
func TestSettingsConfirmsFollowTheirSwitch(t *testing.T) {
	a := testApp()
	tt := newTester(a, true)
	openSettings(t, tt, "交易")
	click(t, tt, "启用下单确认")
	tt.ClickAt(testPoint(findBounds(t, tt, "买入确认").X+8, findBounds(t, tt, "买入确认").Y+8))
	tt.Frame()
	if a.confirmAll || !a.confirmBuy {
		t.Fatalf("with the switch off: all %v, buy %v", a.confirmAll, a.confirmBuy)
	}
	for _, page := range []string{"数据源", "本地接口", "同步", "交易"} {
		click(t, tt, page)
		if tt.HasText("恢复默认") {
			t.Errorf("恢复默认 on %s, which has none of the chart's style", page)
		}
	}
	click(t, tt, "K线")
	if !tt.HasText("恢复默认") {
		t.Error("no 恢复默认 on K线")
	}
}

// What goes together is on one page: the window's look on 外观, the time the
// axes tell on 坐标, the legend with the chart's lines on 图表.
func TestSettingsPagesGroupTheirSettings(t *testing.T) {
	a := testApp()
	tt := newTester(a, true)
	for page, want := range map[string][]string{
		"外观": {"主题", "语言", "界面缩放", "自选列表"},
		"坐标": {"时区", "一天的起点", "日期格式", "时间格式", "坐标文字"},
		"图表": {"背景", "十字光标", "商品名称和周期", "开高低收"},
	} {
		openSettings(t, tt, page)
		for _, label := range want {
			if !tt.HasText(label) {
				t.Errorf("%s has no %s", page, label)
			}
		}
		click(t, tt, "取消")
	}
}

// Cancelling the settings dialog must also roll back the signal message
// template; leaving it edited while the toggle and URL are restored would
// send an unexpected payload on the next signal.
func TestCancelRestoresSignalMessage(t *testing.T) {
	a := testApp()
	original := defaultSignalMessage
	a.set.AutoTrade.SignalMessage = original
	a.set.AutoTrade.SignalHook = true
	a.set.AutoTrade.SignalWebhook = "https://hook.invalid/original"
	a.openSettings()
	a.set.AutoTrade.SignalMessage = `{"contracts":"{{strategy.order.contracts}}"}`
	a.set.AutoTrade.SignalHook = false
	a.set.AutoTrade.SignalWebhook = "https://hook.invalid/changed"
	a.closeSettings(false)
	if a.set.AutoTrade.SignalMessage != original {
		t.Fatalf("message not restored: %q", a.set.AutoTrade.SignalMessage)
	}
	if !a.set.AutoTrade.SignalHook || a.set.AutoTrade.SignalWebhook != "https://hook.invalid/original" {
		t.Fatalf("hook toggle/url not restored: %v %q", a.set.AutoTrade.SignalHook, a.set.AutoTrade.SignalWebhook)
	}
}

// TestWatermarkColorAndSize: 图表 › 水印 takes a color and a size, and the
// watermark is drawn in them (#120).
func TestWatermarkColorAndSize(t *testing.T) {
	a := testApp()
	a.file = filepath.Join(t.TempDir(), "settings.json")
	a.set.Chart.Watermark = true
	a.set.Chart.WatermarkColor = hexColor(mygostyle.Hex("#ff00ff"))
	tt := newTester(a, true)
	painted := func() (n int) {
		tt.Frame()
		tt.Frame()
		img := tt.Image()
		for y := img.Bounds().Min.Y; y < img.Bounds().Max.Y; y++ {
			for x := img.Bounds().Min.X; x < img.Bounds().Max.X; x++ {
				if c := img.RGBAAt(x, y); c.R > 230 && c.B > 230 && c.G < 30 {
					n++
				}
			}
		}
		return n
	}
	standard := painted()
	if standard == 0 {
		t.Fatal("the watermark is not drawn in the color picked")
	}
	openSettings(t, tt, "图表")
	click(t, tt, "水印大小")
	click(t, tt, "128")
	click(t, tt, "确认")
	if got := loadSettings(a.file).Chart.WatermarkSize; got != 128 {
		t.Fatalf("saved watermark size %v, want 128", got)
	}
	if large := painted(); large < standard*3 {
		t.Fatalf("at 128 the watermark paints %d pixels, at 56 %d: want it much larger", large, standard)
	}
}

// TestNewChartsHoldTheirScale: with 坐标 › 自动缩放 › 新开图表默认开启 off, a chart
// opened on another market fixes its price axis at the prices it first shows,
// and panning leaves the axis where it is; on, as before, it fits the bars
// in sight (#120).
func TestNewChartsHoldTheirScale(t *testing.T) {
	a := testApp()
	a.file = filepath.Join(t.TempDir(), "settings.json")
	tt := newTester(a, true)
	openAndPan := func() (before, after prices) {
		t.Helper()
		a.on(a.activeCell(), func() { a.open("ETHUSDT", "1h") })
		a.loading, a.bars, a.atStart = false, fakeBars(600, 3_600_000), true
		a.cell.repaintData()
		tt.Frame()
		tt.Frame()
		before = a.shown
		a.view.offset += 200
		a.cell.repaintData()
		tt.Frame()
		tt.Frame()
		return before, a.shown
	}
	if before, after := openAndPan(); a.scale.manual || before == after {
		t.Fatalf("by default the axis should follow the bars: manual %v, %v then %v", a.scale.manual, before, after)
	}

	openSettings(t, tt, "坐标")
	click(t, tt, "新开图表默认开启")
	click(t, tt, "确认")
	if !loadSettings(a.file).Chart.HoldScale {
		t.Fatal("unchecking 新开图表默认开启 is not saved")
	}
	before, after := openAndPan()
	if !a.scale.manual || before.hi <= before.lo || before != after {
		t.Fatalf("held: manual %v, shown %v then %v after panning; want the first range kept", a.scale.manual, before, after)
	}
}
