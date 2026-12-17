package main

import (
	"bytes"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"candle/lang"
)

// savedApp is testApp saving its settings to a file of the test's own.
func savedApp(t *testing.T) *application {
	a := testApp()
	a.file = filepath.Join(t.TempDir(), "settings.json")
	return a
}

func noticeHas(a *application, s string) bool {
	return slices.ContainsFunc(a.notices, func(n notice) bool { return strings.Contains(n.text, s) })
}

// The top bar's bar size opens the menu of all twelve, 常用 first, then by
// minutes, hours and days; a click shows one, on the top bar's button too,
// and a star puts one among 常用 or takes it off, the menu staying open,
// kept between runs.
func TestFavoriteIntervals(t *testing.T) {
	a := savedApp(t)
	tt := newTester(a, false)
	if !slices.Equal(a.set.FavIntervals, defaultFavIntervals) || tt.HasText("3分") {
		t.Fatalf("starred at first: %v, 3分 on the top bar %v", a.set.FavIntervals, tt.HasText("3分"))
	}
	click(t, tt, "切换周期")
	for _, s := range []string{"分钟", "小时", "天 · 周 · 月", "3分", "30分", "2小时", "12小时", "月线"} {
		if !tt.HasText(s) {
			t.Fatalf("the menu lacks %s", s)
		}
	}
	click(t, tt, "把3分放到顶栏")
	click(t, tt, "把1分从顶栏移除")
	if want := []string{"3m", "5m", "15m", "1h", "4h", "1d", "1w"}; !slices.Equal(a.set.FavIntervals, want) || !a.ivMenu {
		t.Fatalf("after the stars: %v, menu open %v", a.set.FavIntervals, a.ivMenu)
	}
	if got := loadSettings(a.file).FavIntervals; !slices.Equal(got, a.set.FavIntervals) {
		t.Fatalf("kept %v, starred %v", got, a.set.FavIntervals)
	}
	for _, key := range []string{"30m", "2h", "12h", "1M", "3m"} {
		iv, _ := intervalOf(key)
		if !a.ivMenu {
			click(t, tt, "切换周期")
		}
		if err := tt.Click(lang.T(iv.label)); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		tt.Frame()
		if a.interval != key || a.ivMenu {
			t.Fatalf("picked %s: showing %s, menu open %v", iv.label, a.interval, a.ivMenu)
		}
		if _, ok := tt.Find(lang.F("顶栏周期 %s", iv.label)); !ok {
			t.Fatalf("%s chosen, not on the top bar", iv.label)
		}
	}
	// The chart's bar size is kept.
	if a.set.Charts[0].Interval != "3m" || loadSettings(a.file).Charts[0].Interval != "3m" {
		t.Fatalf("the chart's bars kept as %s", loadSettings(a.file).Charts[0].Interval)
	}
}

// The menu's foot makes bar sizes of a number and a unit, days at first:
// 2, 5 and 15 days, each shown and kept in the menu to star or delete; one
// the menu has is shown, not kept twice; one past the most is refused. In
// a short window the list scrolls and the foot stays in it.
func TestMenuMakesIntervals(t *testing.T) {
	a := savedApp(t)
	tt := newTester(a, false)
	add := func(n string, enter bool) {
		t.Helper()
		if !a.ivMenu {
			click(t, tt, "切换周期")
		}
		click(t, tt, "周期数量")
		tt.Type(n)
		tt.Frame()
		if enter {
			tt.Key(0, ui.KeyEnter)
			tt.Frame()
			tt.Frame()
		} else {
			click(t, tt, "添加周期")
		}
	}
	for _, c := range []struct {
		n, iv string
		enter bool
	}{{"2", "2d", false}, {"5", "5d", true}, {"15", "15d", false}, {"2", "2d", true}} {
		add(c.n, c.enter)
		if a.interval != c.iv || a.ivMenu {
			t.Fatalf("%s days added: showing %s, menu open %v, %q", c.n, a.interval, a.ivMenu, a.ivNew.err)
		}
	}
	if want := []string{"2d", "5d", "15d"}; !slices.Equal(a.set.CustomIntervals, want) || len(loadSettings(a.file).CustomIntervals) != 3 {
		t.Fatalf("kept %v, saved %v", a.set.CustomIntervals, loadSettings(a.file).CustomIntervals)
	}
	add("400", false)
	if !a.ivMenu || a.interval != "2d" || len(a.set.CustomIntervals) != 3 || !tt.HasText(lang.T("没有这个周期：最多 1440 分、24 小时、365 日、52 周、12 个月")) {
		t.Fatalf("400 days: menu open %v, showing %s, kept %v", a.ivMenu, a.interval, a.set.CustomIntervals)
	}
	click(t, tt, "月")
	click(t, tt, "周期数量")
	tt.Key(ui.Cmd, ui.KeyA)
	tt.Key(0, ui.KeyBackspace)
	add("3", false)
	if a.interval != "3M" || !slices.Contains(a.set.CustomIntervals, "3M") {
		t.Fatalf("3 months: showing %s, kept %v", a.interval, a.set.CustomIntervals)
	}
	click(t, tt, "切换周期")
	// Seconds head the list: the days made are further down it.
	if r, ok := tt.Find("日线"); ok {
		tt.Scroll(testPoint(r.X+r.W/2, r.Y+r.H/2), 0, 400)
		tt.Frame()
	}
	click(t, tt, "把5日线放到顶栏")
	click(t, tt, "删除自定义周期15日线")
	if !slices.Contains(a.set.FavIntervals, "5d") || slices.Contains(a.set.CustomIntervals, "15d") || !a.ivMenu {
		t.Fatalf("starred %v, kept %v", a.set.FavIntervals, a.set.CustomIntervals)
	}
	click(t, tt, "5日线")
	if a.interval != "5d" {
		t.Fatalf("picked 5日线: showing %s", a.interval)
	}

	tt.Resize(1320, 420)
	tt.Frame()
	click(t, tt, "切换周期")
	foot, ok := tt.Find("添加周期")
	if !ok || foot.Y+foot.H > 420 {
		t.Fatalf("in 420px the foot is at %+v", foot)
	}
	if _, ok := tt.Find("月线"); !ok {
		t.Fatal("the list is not in the menu")
	}
}

// Bar sizes typed with a unit of any case or in Chinese.
func TestParseIntervalUnits(t *testing.T) {
	for in, want := range map[string]string{"2d": "2d", "5D": "5d", "15D": "15d", "2日": "2d", "5天": "5d", "10 日": "10d", "2周": "2w", "3月": "3M", "4小时": "4h", "90分": "90m", "120": "2h"} {
		if iv, ok := parseInterval(in); !ok || iv.key != want {
			t.Errorf("%q: %q %v, want %q", in, iv.key, ok, want)
		}
	}
	for _, in := range []string{"0d", "366d", "2x", "2dd"} {
		if iv, ok := parseInterval(in); ok {
			t.Errorf("%q read as %q", in, iv.key)
		}
	}
}

// A digit typed over the chart opens 切换周期 with it, showing the bar size
// it reads as; Enter switches to it, one the menu lacks, as 7 minutes, kept
// in the menu, whose × deletes it. Digits that are no bar size, more
// minutes than a day (6007 on the way to 600795), are a stock's code,
// which the symbol search takes over.
func TestQuickInterval(t *testing.T) {
	a := savedApp(t)
	tt := newTester(a, false)
	quick := func(key ui.Key, digit, more string) {
		t.Helper()
		typeKey(tt, 0, key, digit) // the key and its text, as a keyboard sends them
		tt.Frame()
		tt.Frame()
		if !a.ivq.open || a.ivq.text != digit {
			t.Fatalf("%s typed: open %v, %q in it", digit, a.ivq.open, a.ivq.text)
		}
		if more != "" {
			tt.Type(more)
			tt.Frame()
			tt.Frame()
		}
	}
	for _, c := range []struct {
		key         ui.Key
		digit, more string
		badge, iv   string
	}{
		{ui.Key5, "5", "", "5分", "5m"},
		{ui.Key4, "4", "h", "4小时", "4h"},
		{ui.Key1, "1", "M", "月线", "1M"},
		{ui.Key1, "1", "m", "1分", "1m"},
		{ui.Key2, "2", "40", "4小时", "4h"},
		{ui.Key1, "1", "d", "日线", "1d"},
	} {
		quick(c.key, c.digit, c.more)
		if !tt.HasText(c.badge) || !tt.HasText("回车切换") {
			t.Fatalf("%s%s: no %s shown", c.digit, c.more, c.badge)
		}
		tt.Key(0, ui.KeyEnter)
		tt.Frame()
		tt.Frame()
		if a.ivq.open || a.interval != c.iv {
			t.Fatalf("%s%s and Enter: open %v, showing %s", c.digit, c.more, a.ivq.open, a.interval)
		}
	}
	quick(ui.Key7, "7", "")
	if !tt.HasText("7分") || !tt.HasText("回车切换，并加进周期菜单") {
		t.Fatal("7: not read as 7 minutes to keep")
	}
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	tt.Frame()
	if a.interval != "7m" || !slices.Equal(a.set.CustomIntervals, []string{"7m"}) {
		t.Fatalf("7 and Enter: showing %s, kept %v", a.interval, a.set.CustomIntervals)
	}
	if got := loadSettings(a.file).CustomIntervals; !slices.Equal(got, []string{"7m"}) {
		t.Fatalf("saved %v", got)
	}
	click(t, tt, "切换周期")
	if _, ok := tt.Find("删除自定义周期7分"); !ok {
		t.Fatal("7分 not in the menu to delete")
	}
	if _, ok := tt.Find("删除自定义周期5分"); ok {
		t.Fatal("5分, not the user's own, can be deleted")
	}
	click(t, tt, "删除自定义周期7分")
	if len(a.set.CustomIntervals) != 0 {
		t.Fatalf("deleted 7分: kept %v", a.set.CustomIntervals)
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	quick(ui.Key2, "2", "5h")
	if !tt.HasText("没有这个周期") {
		t.Fatal("25h: no word that there is no such bar size")
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if a.ivq.open {
		t.Fatal("Escape left it open")
	}
	quick(ui.Key6, "6", "00")
	if !a.ivq.open || !tt.HasText("10小时") {
		t.Fatal("600: not read as 10 hours")
	}
	tt.Type("7")
	tt.Frame()
	tt.Frame()
	if a.ivq.open || !a.symSearch || a.query != "6007" {
		t.Fatalf("6007: interval box open %v, symbol search open %v with %q", a.ivq.open, a.symSearch, a.query)
	}
	for range 2 { // the first empties the search, the second closes it
		tt.Key(0, ui.KeyEscape)
		tt.Frame()
		tt.Frame()
	}
	if a.symSearch {
		t.Fatal("Escape left the symbol search open")
	}
	quick(ui.Key2, "2", "40")
	if !a.ivq.open || a.symSearch {
		t.Fatal("240, 4 hours, went to the symbol search")
	}
}

// The chart type's button shows its icon and a menu of the five types.
func TestChartTypeMenu(t *testing.T) {
	a := testApp()
	tt := newTester(a, false)
	for _, o := range chartTypes[1:] {
		click(t, tt, "图表类型")
		click(t, tt, o.label)
		if a.set.Chart.Type != o.key || a.typeMenu {
			t.Fatalf("picked %s: type %q, menu open %v", o.label, a.set.Chart.Type, a.typeMenu)
		}
	}
}

// ↩ and ↪ take back and do again the drawings' changes, as ⌘Z does; with
// nothing to, they do nothing.
func TestUndoRedoButtons(t *testing.T) {
	a := testApp()
	tt := newTester(a, false)
	click(t, tt, "撤销画线")
	a.addHLine(80000)
	tt.Frame()
	if n := len(a.set.Drawings["BTCUSDT"]); n != 1 {
		t.Fatalf("%d drawings after a line", n)
	}
	click(t, tt, "撤销画线")
	if n := len(a.set.Drawings["BTCUSDT"]); n != 0 || len(a.redo) != 1 {
		t.Fatalf("after ↩: %d drawings", n)
	}
	click(t, tt, "重做画线")
	if n := len(a.set.Drawings["BTCUSDT"]); n != 1 {
		t.Fatalf("after ↪: %d drawings", n)
	}
}

// The camera copies the chart as a picture, twice its size, or saves it
// under a name of the market, its bars and the time.
func TestSnapshot(t *testing.T) {
	a := testApp()
	var copied, saved []byte
	var name string
	a.copyImage = func(b []byte) error { copied = b; return nil }
	a.saveImage = func(n string, b []byte) (string, error) { name, saved = n, b; return "/tmp/shot.png", nil }
	tt := newTester(a, true)
	click(t, tt, "图表截图")
	click(t, tt, "复制图表图片")
	img, err := png.Decode(bytes.NewReader(copied))
	if err != nil {
		t.Fatalf("copied no PNG: %v", err)
	}
	if b := img.Bounds(); b.Dx() != int(2*a.bounds.W) || b.Dy() != int(2*a.bounds.H) {
		t.Fatalf("a picture %v of a chart %+v", b, a.bounds)
	}
	colors := map[[3]uint32]bool{}
	for y := 0; y < img.Bounds().Dy(); y += 7 {
		for x := 0; x < img.Bounds().Dx(); x += 7 {
			r, g, b, _ := img.At(x, y).RGBA()
			colors[[3]uint32{r >> 8, g >> 8, b >> 8}] = true
		}
	}
	if len(colors) < 20 || !noticeHas(a, "已复制图表图片到剪贴板") {
		t.Fatalf("%d colors in the picture; notices %v", len(colors), a.notices)
	}
	click(t, tt, "图表截图")
	click(t, tt, "保存图表图片…")
	if _, err := png.Decode(bytes.NewReader(saved)); err != nil || !strings.HasPrefix(name, "BTCUSDT-1h-") || !strings.HasSuffix(name, ".png") {
		t.Fatalf("saved %q: %v", name, err)
	}
	if !noticeHas(a, "已保存图表图片：/tmp/shot.png") {
		t.Fatalf("notices %v", a.notices)
	}
}

// The bottom bar's ranges fit the newest bars back to their start: in the
// chart's bars when twenty to five hundred of them do, else in bars of
// their own, fitted as they come.
func TestRangePresets(t *testing.T) {
	a := testApp()
	tt := newTester(a, false)
	firstShown := func() time.Time {
		from, _ := a.view.span(a.plotW, len(a.bars))
		return time.UnixMilli(a.bars[from].T)
	}
	newest := time.UnixMilli(a.bars[len(a.bars)-1].T)
	click(t, tt, "5天")
	if a.interval != "1h" || math.Abs(newest.Sub(firstShown()).Hours()-5*24) > 2 {
		t.Fatalf("5天 on hours: %s from %v to %v", a.interval, firstShown(), newest)
	}
	click(t, tt, "1天")
	if a.interval != "1h" || math.Abs(newest.Sub(firstShown()).Hours()-24) > 2 {
		t.Fatalf("1天 on hours: %s from %v", a.interval, firstShown())
	}
	click(t, tt, "1年")
	if a.interval != "1d" || a.pendingFit != "1Y" {
		t.Fatalf("1年 on hours: %s, waiting to fit %q", a.interval, a.pendingFit)
	}
	a.loading, a.bars = false, fakeBars(900, 86_400_000) // the days come
	a.historyChanged()
	a.cell.repaintData()
	a.publishUI()
	tt.Frame()
	tt.Frame()
	newest = time.UnixMilli(a.bars[len(a.bars)-1].T)
	if a.pendingFit != "" || math.Abs(newest.Sub(firstShown()).Hours()/24-365) > 3 {
		t.Fatalf("1年 once the days came: from %v to %v, waiting %q", firstShown(), newest, a.pendingFit)
	}
	click(t, tt, "全部")
	if a.interval != "1w" || a.pendingFit != "All" {
		t.Fatalf("全部 on days: %s, waiting %q", a.interval, a.pendingFit)
	}
	a.loading, a.bars = false, fakeBars(300, 604_800_000)
	tt.Frame()
	tt.Frame()
	if from, to := a.view.span(a.plotW, len(a.bars)); from != 0 || to != len(a.bars)-1 {
		t.Fatalf("全部: bars %d to %d of %d in sight", from, to, len(a.bars))
	}
}

// 转到日期 opens at the date in the middle of the chart; a date typed
// centers its bar, an older one once the pages before it come, and a date
// written wrong says how to write one.
func TestGotoDate(t *testing.T) {
	a := testApp()
	a.atStart = false
	tt := newTester(a, false)
	n := len(a.bars)
	mid := func() int { return int(a.view.index(a.plotW/2, a.plotW, len(a.bars)) + 0.5) }
	click(t, tt, "转到日期")
	want := time.UnixMilli(a.bars[mid()].T).In(a.set.Chart.loc()).Format("2006-01-02 15:04")
	if !a.gotoOpen || a.gotoText != want {
		t.Fatalf("opened %v at %q, want %q", a.gotoOpen, a.gotoText, want)
	}
	a.gotoText = "2026/13/45"
	click(t, tt, "转到")
	if !a.gotoOpen || a.gotoErr == "" || !tt.HasText(a.gotoErr) {
		t.Fatalf("a wrong date: open %v, %q", a.gotoOpen, a.gotoErr)
	}
	a.gotoText = time.UnixMilli(a.bars[300].T).In(a.set.Chart.loc()).Format("2006-01-02 15:04")
	click(t, tt, "转到")
	if a.gotoOpen || mid() != 300 {
		t.Fatalf("went to bar 300: open %v, bar %d in the middle", a.gotoOpen, mid())
	}
	// Older than the bars loaded: the page before them is asked for.
	target := a.bars[0].T - 200*3_600_000
	click(t, tt, "转到日期")
	a.gotoText = time.UnixMilli(target).In(a.set.Chart.loc()).Format("2006-01-02 15:04")
	click(t, tt, "转到")
	if a.gotoAt != target || !a.older {
		t.Fatalf("an older date: waiting for %d (%d), asking for older %v", a.gotoAt, target, a.older)
	}
	older := fakeBars(n+1000, 3_600_000)[:1000]
	a.olderCame(older, nil)
	tt.Frame()
	tt.Frame()
	if a.gotoAt != 0 || a.bars[mid()].T != target {
		t.Fatalf("once the page came: waiting %d, the middle %v, want %v", a.gotoAt, time.UnixMilli(a.bars[mid()].T), time.UnixMilli(target))
	}
}

// The clock tells the time in the chart's zone with its offset from UTC;
// a click picks another zone, kept.
func TestClockAndZone(t *testing.T) {
	a := savedApp(t)
	tt := newTester(a, false)
	click(t, tt, "时区")
	click(t, tt, "东京")
	if a.set.Chart.Zone != "Asia/Tokyo" || a.zoneMenu || loadSettings(a.file).Chart.Zone != "Asia/Tokyo" {
		t.Fatalf("picked Tokyo: zone %q, kept %q", a.set.Chart.Zone, loadSettings(a.file).Chart.Zone)
	}
	tt.Frame()
	if got := a.clockLabel(time.Unix(1_000_000, 0)); got != "22:46:40 UTC+9" {
		t.Fatalf("Tokyo clock at tester epoch: %q", got)
	}
	clock := findBounds(t, tt, "时区")
	chart := a.activeCell().chartEl.Bounds()
	axis := ui.Rect{X: chart.X + chart.W - axisW, Y: chart.Y, W: axisW, H: chart.H}
	pixels := func(r ui.Rect) []byte {
		img := tt.Image()
		var pixels []byte
		for y := int(r.Y); y < int(r.Y+r.H); y++ {
			pixels = append(pixels, img.Pix[img.PixOffset(int(r.X), y):img.PixOffset(int(r.X+r.W), y)]...)
		}
		return pixels
	}
	clockBefore, axisBefore := pixels(clock), pixels(axis)
	before := tt.Stats()
	tt.Advance(time.Second)
	if bytes.Equal(clockBefore, pixels(clock)) || bytes.Equal(axisBefore, pixels(axis)) {
		t.Fatal("expected both the clock and the candle countdown to change at the next second")
	}
	if after := tt.Stats(); after.Made != before.Made || after.Measured != before.Measured || after.Bindings != before.Bindings {
		t.Fatalf("clock tick ran view or layout work: before %+v, after %+v", before, after)
	}
	winter := time.Date(2026, 12, 2, 0, 0, 0, 0, time.UTC)
	for zone, want := range map[string]string{"UTC": "UTC", "Asia/Shanghai": "UTC+8", "America/New_York": "UTC-5", "Asia/Kolkata": "UTC+5:30"} {
		if got := zoneLabel(zoneOf(zone), winter); got != want {
			t.Errorf("%s: %s, want %s", zone, got, want)
		}
	}
}

// plotPoint is where price shows in the chart's plot, x DIPs in.
func plotPoint(a *application, x float32, price float64) (float32, float32) {
	return chartLeft(a) + x, chartTop(a) + a.shown.y(price, a.axis)
}

// hoverPlus puts the pointer on the plot at y, then on the ⊕ by the price
// axis, which stays where it was.
func hoverPlus(t *testing.T, tt *ui.Tester, a *application, y float32) ui.Rect {
	t.Helper()
	tt.MoveTo(testPoint(chartLeft(a)+400, y))
	tt.Frame()
	tt.Frame()
	r, ok := tt.Find("在这个价格添加警报或水平线")
	if !ok {
		t.Fatal("no ⊕ with the pointer on the chart")
	}
	price := a.plus.price
	tt.MoveTo(testPoint(r.X+r.W/2, r.Y+r.H/2))
	tt.Frame()
	tt.Frame()
	if r2, ok := tt.Find("在这个价格添加警报或水平线"); !ok || r2 != r || a.plus.price != price {
		t.Fatalf("the ⊕ moved under the pointer: %+v -> %+v, %v -> %v", r, r2, price, a.plus.price)
	}
	return r
}

// The ⊕ by the price axis adds an alert where the crosshair is, at once,
// drawn as an amber line across the chart; or a horizontal line there.
func TestPlusButton(t *testing.T) {
	a := savedApp(t)
	tt := newTester(a, false)
	price := a.bars[len(a.bars)-1].C * 1.002
	_, y := plotPoint(a, 400, price)
	r := hoverPlus(t, tt, a, y)
	at := a.plus.price
	if math.Abs(at-price) > price*0.0005 {
		t.Fatalf("⊕ at %v, the pointer at %v", at, price)
	}
	tt.ClickAt(testPoint(r.X+r.W/2, r.Y+r.H/2))
	tt.Frame()
	tt.Frame()
	text := a.commaPrice("BTCUSDT", at)
	click(t, tt, "在 "+text+" 添加警报")
	if len(a.set.Alerts) != 1 {
		t.Fatalf("%d alerts", len(a.set.Alerts))
	}
	al := a.set.Alerts[0]
	if al.Symbol != "BTCUSDT" || al.Price != at || al.Cond != "cross" || !al.Once || !al.Active || !noticeHas(a, "已添加警报：BTCUSDT 穿过 "+text) {
		t.Fatalf("the alert %+v; notices %v", al, a.notices)
	}
	if got := loadSettings(a.file).Alerts; len(got) != 1 || got[0] != al {
		t.Fatalf("kept %+v", got)
	}
	// Its line across the chart, amber, and its label on the price axis.
	tt.MoveTo(testPoint(1319, 819))
	tt.Frame()
	tt.Frame()
	img := tt.Image()
	k := paletteFor(false)
	ly := int(chartTop(a) + a.shown.y(at, a.axis))
	amber := 0
	for x := int(chartLeft(a)); x < int(chartLeft(a)+a.plotW); x++ {
		for dy := -1; dy <= 1; dy++ {
			if near8(img.RGBAAt(x, ly+dy), k.amber, 80) {
				amber++
				break
			}
		}
	}
	if amber < int(a.plotW)/3 {
		t.Fatalf("%d amber pixels of %v along the alert's line", amber, a.plotW)
	}

	hoverPlus(t, tt, a, y)
	tt.ClickAt(testPoint(r.X+r.W/2, r.Y+r.H/2))
	tt.Frame()
	tt.Frame()
	click(t, tt, "在 "+a.commaPrice("BTCUSDT", a.plus.price)+" 画水平线")
	ds := a.set.Drawings["BTCUSDT"]
	if len(ds) != 1 || ds[0].Kind != "hline" || ds[0].Pts[0].P != a.plus.price {
		t.Fatalf("drawings %+v", ds)
	}
	click(t, tt, "撤销画线")
	if len(a.set.Drawings["BTCUSDT"]) != 0 {
		t.Fatal("↩ left the line")
	}
}

// A right click on the candles offers an alert at its price, opening the
// alerts on the form for it.
func TestAlertFromChartMenu(t *testing.T) {
	a := testApp()
	tt := newTester(a, false)
	price := a.bars[len(a.bars)-1].C
	x, y := plotPoint(a, 300, price)
	tt.MoveTo(testPoint(x, y))
	tt.Frame()
	tt.RightClickAt(testPoint(x, y))
	item := ""
	for _, s := range tt.Menu() {
		if strings.HasPrefix(s, "在 ") && strings.HasSuffix(s, " 添加警报…") {
			item = s
		}
	}
	if item == "" {
		t.Fatalf("no alert in the menu: %v", tt.Menu())
	}
	if err := tt.ChooseMenuItem(item); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tt.Frame()
	if !a.alertsOpen || a.af.symbol != "BTCUSDT" || "在 "+commas(a.af.price)+" 添加警报…" != item {
		t.Fatalf("chose %q: open %v, form %+v", item, a.alertsOpen, a.af)
	}
}

// The alerts dialog makes one of the form, and lists them with their
// states, a pause, a resume and a delete each.
func TestAlertsDialog(t *testing.T) {
	a := savedApp(t)
	a.set.Alerts = []priceAlert{{ID: 1, Symbol: "BTCUSDT", Price: 90000, Cond: "up", Once: true, TriggeredAt: time.Now().UnixMilli()}}
	a.alertID = 1
	tt := newTester(a, true)
	click(t, tt, "警报")
	if !a.alertsOpen || a.af.price != a.priceText("BTCUSDT", a.bars[len(a.bars)-1].C) {
		t.Fatalf("opened %v with the price %q", a.alertsOpen, a.af.price)
	}
	if !slices.ContainsFunc(tt.Texts(), func(s string) bool { return strings.HasPrefix(s, "已触发 ") }) {
		t.Fatal("the fired alert does not say so")
	}
	click(t, tt, "下穿")
	click(t, tt, "每次")
	a.af.price, a.af.note = "x", ""
	click(t, tt, "创建警报")
	if len(a.set.Alerts) != 1 || !tt.HasText(lang.T("价格要是大于 0 的数字")) {
		t.Fatalf("a price of x: %d alerts", len(a.set.Alerts))
	}
	a.af.price, a.af.note = "78,500.5", "support"
	click(t, tt, "创建警报")
	if len(a.set.Alerts) != 2 {
		t.Fatalf("%d alerts", len(a.set.Alerts))
	}
	al := a.set.Alerts[1]
	if al.Price != 78500.5 || al.Cond != "down" || al.Once || !al.Active || al.Note != "support" || al.ID != 2 {
		t.Fatalf("made %+v", al)
	}
	if !tt.HasText("监控中") || a.activeAlertCount() != 1 {
		t.Fatal("the new one is not watching")
	}
	click(t, tt, "暂停这个警报")
	if a.set.Alerts[1].Active || !tt.HasText("已暂停") {
		t.Fatal("暂停 left it watching")
	}
	click(t, tt, "恢复这个警报")
	if !a.set.Alerts[1].Active {
		t.Fatal("恢复 left it paused")
	}
	if got := loadSettings(a.file).Alerts; len(got) != 2 || got[1] != a.set.Alerts[1] {
		t.Fatalf("kept %+v", got)
	}
	r, _ := tt.Find("删除警报")
	tt.ClickAt(testPoint(r.X+r.W/2, r.Y+r.H/2)) // the newest first
	tt.Frame()
	tt.Frame()
	if len(a.set.Alerts) != 1 || a.set.Alerts[0].ID != 1 {
		t.Fatalf("after deleting the newest: %+v", a.set.Alerts)
	}
}

// Alerts fire as the price crosses them, from the price before: up, down
// or either way, once or again after a minute, on the chart and on the
// desktop, kept as fired; the first price heard only says where it is.
func TestAlertsFire(t *testing.T) {
	a := savedApp(t)
	var desk []string
	a.notifyDesktop = func(title, body string) { desk = append(desk, title+"|"+body) }
	for _, al := range []priceAlert{
		{Symbol: "ETHUSDT", Price: 100, Cond: "up", Once: true},
		{Symbol: "ETHUSDT", Price: 90, Cond: "down", Once: true},
		{Symbol: "ETHUSDT", Price: 95, Cond: "cross", Note: "mid"},
	} {
		a.addAlert(al)
	}
	fired := func(ids ...int64) {
		t.Helper()
		var got []int64
		for _, al := range a.set.Alerts {
			if al.TriggeredAt > 0 {
				got = append(got, al.ID)
			}
		}
		if !slices.Equal(got, ids) {
			t.Fatalf("fired %v, want %v", got, ids)
		}
	}
	a.checkAlerts("ETHUSDT", 101) // first heard: above 100 already
	fired()
	a.checkAlerts("ETHUSDT", 99)
	a.checkAlerts("ETHUSDT", 100) // up through 100
	fired(1)
	if a.set.Alerts[0].Active || len(desk) != 1 || !strings.HasPrefix(desk[0], "OpenBar 价格警报|警报触发：ETHUSDT 上穿 100.") {
		t.Fatalf("once fired: %+v, desktop %v", a.set.Alerts[0], desk)
	}
	a.checkAlerts("ETHUSDT", 94) // down through 95
	fired(1, 3)
	if !strings.HasSuffix(desk[1], "\nmid") || !a.set.Alerts[2].Active {
		t.Fatalf("the cross: desktop %q, %+v", desk[1], a.set.Alerts[2])
	}
	a.checkAlerts("ETHUSDT", 89) // down through 90
	fired(1, 2, 3)
	a.checkAlerts("ETHUSDT", 96) // through 95 again within the minute
	a.checkAlerts("ETHUSDT", 101)
	if len(desk) != 3 {
		t.Fatalf("fired again within the minute, or once ones again: %v", desk)
	}
	a.set.Alerts[2].TriggeredAt -= alertCooldown.Milliseconds()
	a.checkAlerts("ETHUSDT", 94)
	if len(desk) != 4 || !noticeHas(a, "警报触发：") {
		t.Fatalf("a minute on, through 95: %v", desk)
	}
	kept := loadSettings(a.file).Alerts
	if len(kept) != 3 || kept[0].Active || kept[1].Active || !kept[2].Active || kept[0].TriggeredAt == 0 {
		t.Fatalf("kept %+v", kept)
	}
	// An alert's market is followed though the watchlist lacks it.
	a.addAlert(priceAlert{Symbol: "SSE:600795", Price: 6, Cond: "up", Once: true})
	if !slices.Contains(a.quotedSymbols(), "SSE:600795") || slices.Contains(a.watchedSymbols(), "SSE:600795") {
		t.Fatalf("followed %v", a.quotedSymbols())
	}
}

// The top bar keeps every control in the window down to its narrowest,
// the starred bar sizes going into their menu and the buttons' words away
// as the room runs out; the chart's bar size stays.
func TestTopBarFitsNarrowWindows(t *testing.T) {
	a := testApp()
	tt := newTester(a, false)
	for _, width := range []int{1320, 1080, 960} {
		tt.Resize(float32(width), 820)
		tt.Frame()
		tt.Frame()
		for _, label := range []string{"图表设置", "自选列表的位置", "图表截图", "警报", "指标", "切换周期", onBarName("1小时"), "时区", "转到日期"} {
			if r, ok := tt.Find(label); !ok || r.X+r.W > float32(width) {
				t.Errorf("%d wide: %s at %+v", width, label, r)
			}
		}
		if r, ok := tt.Find("实时"); !ok || r.X+r.W > float32(width) {
			t.Errorf("%d wide: the stream's state at %+v", width, r)
		}
	}
}

// wave3App is a chart with alerts on it, watching, fired and paused, for
// a person to look at.
func wave3App() *application {
	a := testApp()
	last := a.bars[len(a.bars)-1].C
	a.set.Alerts = []priceAlert{
		{ID: 1, Symbol: "BTCUSDT", Price: a.roundPrice("BTCUSDT", last*1.004), Cond: "up", Active: true, Once: true, Note: "breakout"},
		{ID: 2, Symbol: "BTCUSDT", Price: a.roundPrice("BTCUSDT", last*0.993), Cond: "cross", Active: true},
		{ID: 3, Symbol: "ETHUSDT", Price: 3200, Cond: "down", Once: true, TriggeredAt: time.Now().Add(-2 * time.Hour).UnixMilli()},
		{ID: 4, Symbol: "BTCUSDT", Price: 90000, Cond: "up", Once: true},
	}
	a.alertID = 4
	return a
}

// TestWave3Shots saves Wave 3's screens to CANDLE_SHOTS, for a person to
// look at: the chart with its top and bottom bars, an alert's line and the
// ⊕ under the pointer, the menu of bar sizes, the alerts and 转到日期.
func TestWave3Shots(t *testing.T) {
	if os.Getenv("CANDLE_SHOTS") == "" {
		t.Skip("CANDLE_SHOTS names no folder")
	}
	for _, dark := range []bool{false, true} {
		name := map[bool]string{false: "light", true: "dark"}[dark]
		a := wave3App()
		tt := newTester(a, dark)
		_, y := plotPoint(a, 520, a.bars[len(a.bars)-1].C*1.0015)
		tt.MoveTo(testPoint(chartLeft(a)+520, y))
		tt.Frame()
		tt.Frame()
		shot(t, tt, "main-"+name)

		a = wave3App()
		tt = newTester(a, dark)
		click(t, tt, "警报")
		a.set.AlertsEvery = true
		tt.Frame()
		tt.Frame()
		shot(t, tt, "alerts-dialog-"+name)
	}
	a := wave3App()
	tt := newTester(a, false)
	click(t, tt, "切换周期")
	shot(t, tt, "intervals-popover-light")
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	click(t, tt, "转到日期")
	shot(t, tt, "goto-date-light")
	a.gotoOpen = false
	tt.Resize(1080, 820)
	tt.Frame()
	tt.Frame()
	shot(t, tt, "main-1080-light")
	tt.Resize(960, 820)
	tt.Frame()
	tt.Frame()
	shot(t, tt, "main-960-light")
}

// Wave 3's bars, menus and dialogs say nothing in Chinese in English.
func TestWave3English(t *testing.T) {
	lang.Set("en")
	t.Cleanup(func() { lang.Set("") })
	a := testApp()
	a.set.Alerts = []priceAlert{
		{ID: 1, Symbol: "BTCUSDT", Price: 90000, Cond: "up", Once: true, TriggeredAt: time.Now().UnixMilli()},
		{ID: 2, Symbol: "BTCUSDT", Price: 70000, Cond: "cross", Active: true, Note: "floor"},
		{ID: 3, Symbol: "ETHUSDT", Price: 2000, Cond: "down", Active: false},
	}
	tt := newTester(a, false)
	look := func(where string) {
		t.Helper()
		tt.Frame()
		tt.Frame()
		for _, s := range append(tt.Texts(), tt.Menu()...) {
			if han(s) {
				t.Errorf("%s: %q", where, s)
			}
		}
	}
	look("chart")
	click(t, tt, "Change interval")
	look("intervals menu")
	tt.Key(0, ui.KeyEscape)
	click(t, tt, "Chart type")
	look("chart types")
	tt.Key(0, ui.KeyEscape)
	click(t, tt, "Chart snapshot")
	look("snapshot menu")
	tt.Key(0, ui.KeyEscape)
	click(t, tt, "Time zone")
	look("time zones")
	tt.Key(0, ui.KeyEscape)
	_, y := plotPoint(a, 400, a.bars[len(a.bars)-1].C)
	tt.MoveTo(testPoint(chartLeft(a)+400, y))
	tt.Frame()
	tt.Frame()
	click(t, tt, "Add an alert or a horizontal line at this price")
	look("⊕ menu")
	tt.Key(0, ui.KeyEscape)
	tt.RightClickAt(testPoint(chartLeft(a)+400, y))
	look("chart menu")
	tt.CloseMenu()
	click(t, tt, "Alert")
	a.af.price = "x"
	a.submitAlert()
	look("alerts")
	click(t, tt, "All")
	look("all alerts")
	a.alertsOpen = false
	a.publishUI()
	tt.Frame()
	tt.Frame()
	click(t, tt, "Go to date")
	a.gotoText = "x"
	a.submitGoto()
	look("go to date")
	a.gotoOpen = false
	a.publishUI()
	tt.Frame()
	typeKey(tt, 0, ui.Key4, "4")
	look("change interval")
	tt.Type("h")
	look("change interval 4h")
}

// Seconds' bars show only where the market's feed has them (#113): the menu
// offers 15秒 on Binance's spot pair, and the chart takes it; on a
// perpetual, which has no seconds' bars, the menu leaves them out, a chart
// opened on it at 15 seconds shows minutes, and 15s typed over the chart is
// refused.
func TestSecondsOnlyWhereTheFeedHasThem(t *testing.T) {
	a := savedApp(t)
	tt := newTester(a, false)
	click(t, tt, "切换周期")
	click(t, tt, "15秒")
	if a.interval != "15s" {
		t.Fatalf("15秒 picked on BTCUSDT: showing %s", a.interval)
	}

	a.on(a.activeCell(), func() { a.open("BTCUSDT.P", a.interval) }) // as the search opens a market, at the chart's bar size
	tt.Frame()
	tt.Frame()
	if a.interval != "1m" {
		t.Fatalf("the perpetual opened at 15 seconds shows %s, want 1m", a.interval)
	}
	click(t, tt, "切换周期")
	if tt.HasText("15秒") || tt.HasText("5秒") {
		t.Fatal("the menu offers seconds on a perpetual")
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	typeKey(tt, 0, ui.Key1, "1")
	tt.Frame()
	tt.Type("5s")
	tt.Frame()
	tt.Frame()
	if !tt.HasText("这个品种没有秒级 K 线") {
		t.Fatalf("15s typed on a perpetual: %q", a.ivq.text)
	}
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if a.interval != "1m" {
		t.Fatalf("15s and Enter on a perpetual: showing %s", a.interval)
	}
}
