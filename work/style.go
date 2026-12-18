package main

import (
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo"
	mygostyle "github.com/egoist/mygo/style"

	"candle/lang"
)

// style is how the chart looks, as the settings dialog sets it. The empty
// string is the default of each choice, and an unset color follows the theme.
type style struct {
	// 商品
	Type                                   string  // "" candles, "hollow", "heikin", "renko", "bars", "line", "area", "baseline", "footprint"
	RenkoBox                               float64 `json:",omitempty"` // Renko brick size; 0 for automatic ATR(14)
	Up, Down                               hexColor
	Body, Borders, Wick                    bool
	BorderUp, BorderDown, WickUp, WickDown hexColor // unset, the body's
	Ink                                    string   // up and down for labels, text and lines: "" the body's unless lost on the background, then the border's; "body"; "custom"
	InkUp, InkDown                         hexColor // Ink "custom"'s; unset, as for ""
	Line                                   hexColor // of line and area charts
	PrevClose                              bool     // a bar's color by its move from the last close
	Volume                                 bool
	Precision                              int    // decimals, -1 the market's
	Zone                                   string // IANA, "" this machine's
	ClickIntraday                          bool   // a click on a day's candle opens its minutes, as a double click does

	// 状态行
	Title, Values, Change, VolumeValue bool
	Logo                               bool // the coin's icon before its name
	IndTitles, IndInputs               bool // an indicator's name, and its inputs after it

	// 坐标
	Scale     string // "", "percent", "log"
	PriceOnly bool   // the auto scale fits the candles alone, not the indicators over them
	// HoldScale opens a chart with its price axis fixed at the prices it
	// first shows, in place of scaling itself to the bars in sight.
	HoldScale bool   `json:",omitempty"`
	Buttons   string // the 自动 and 对数 switches: "" while the pointer is on the axis, "always", "never"
	NoOverlap bool
	LastPrice string // "" label and line, "value", "line", "none"
	IndValues bool   // the indicators' newest values on the axes
	Countdown bool
	HighLow   bool // the highest and lowest prices in sight, labeled on the price axis
	// HighLowMarks labels them beside their bars, at the tips of the wicks,
	// as TradingView and 同花顺 do.
	HighLowMarks bool
	Weekday      bool
	DateFormat   string // a Go layout
	Clock12      bool

	// 版面
	Theme                   string // "", "light", "dark"
	Background              hexColor
	VertGrid, HorzGrid      bool
	VertColor, HorzColor    hexColor
	Breaks                  bool     // a line where each day begins, on bars under a day
	BreakColor              hexColor // unset, the theme's
	BreakStyle              string   // "" dashed, "dotted", "solid"
	BreakWidth              int      // in pixels, 1–4
	BreakZone               string   // when a day begins: "" midnight in the chart's zone, "utc" midnight UTC, as Binance's daily bars
	Cross                   hexColor
	CrossStyle              string // "" dashed, "dotted", "solid"
	Watermark               bool
	WatermarkColor          hexColor // unset, the theme's text, faint
	WatermarkSize           float64  // its font size, 0 watermarkSize
	TextSize                float64
	TextColor               hexColor
	TopMargin, BottomMargin float64 // percent of the plot left above and below the candles
	RightBars               float64 // room right of the newest bar, in bars
	// LockEdges keeps scrolling and zooming within the first and last bars:
	// see view.lock.
	LockEdges bool `json:",omitempty"`
	// Watchlist is where the search and the watchlist go: "" in a column
	// right of the charts, "bottom" in a band under them WatchH high,
	// "hidden" nowhere.
	Watchlist string
	WatchH    float64
	// WatchW is the column's width on the right, dragged by its left edge;
	// WatchDetail shows the chart's market under it, WatchDetailH high.
	WatchW       float64
	WatchDetail  bool
	WatchDetailH float64
	// WatchFolded is the column folded away to a strip on its edge, which
	// opens it again; its width is kept for then.
	WatchFolded bool `json:",omitempty"`
	// Zoom zooms the whole window, as a browser zooms a page: 0 is 1.
	Zoom float64
	// TabWidth is how wide a tab is while the strip has room: 0 is tabWidth.
	TabWidth float64 `json:",omitempty"`
}

// tabWidths are the tab widths the settings offer, "" the default.
var tabWidths = []option{{"120", "窄"}, {"", "标准"}, {"220", "宽"}, {"280", "很宽"}}

// tabWidth is how wide a tab is while the strip has room.
func (st style) tabWidth() float64 {
	if st.TabWidth == 0 {
		return tabWidth
	}
	return st.TabWidth
}

func defaultStyle() style {
	return style{
		Body: true, Borders: true, Wick: true, Volume: true, Precision: -1,
		Title: true, Values: true, Change: true, VolumeValue: true, Logo: true, IndTitles: true, IndInputs: true,
		NoOverlap: true, IndValues: true, Countdown: true, HighLowMarks: true, Weekday: true, DateFormat: "2006-01-02",
		VertGrid: true, HorzGrid: true, BreakWidth: 1, TextSize: 12, TopMargin: 8, BottomMargin: 22, RightBars: 6,
		WatchH: 220, WatchW: watchW, WatchDetail: true, WatchDetailH: 212,
	}
}

// fix puts back what a damaged file leaves out of range.
func (st *style) fix() {
	d := defaultStyle()
	switch st.Type {
	case "", "hollow", "heikin", "renko", "bars", "line", "area", "baseline", "footprint":
	default:
		st.Type = ""
	}
	if st.RenkoBox < 0 || math.IsNaN(st.RenkoBox) || math.IsInf(st.RenkoBox, 0) {
		st.RenkoBox = 0
	}
	if st.TextSize < 9 || st.TextSize > 16 {
		st.TextSize = d.TextSize
	}
	if st.TopMargin < 0 || st.TopMargin > 40 {
		st.TopMargin = d.TopMargin
	}
	if st.BottomMargin < 0 || st.BottomMargin > 60 {
		st.BottomMargin = d.BottomMargin
	}
	if st.RightBars < 0 || st.RightBars > 200 {
		st.RightBars = d.RightBars
	}
	if st.Precision < -1 || st.Precision > 10 {
		st.Precision = -1
	}
	if st.DateFormat == "" {
		st.DateFormat = d.DateFormat
	}
	if st.BreakWidth < 1 || st.BreakWidth > 4 {
		st.BreakWidth = d.BreakWidth
	}
	switch st.Watchlist {
	case "", "bottom", "hidden":
	default:
		st.Watchlist = ""
	}
	if st.WatchH < watchMinH || st.WatchH > 4000 {
		st.WatchH = d.WatchH
	}
	if st.WatchW == 0 {
		st.WatchW = d.WatchW
	}
	st.WatchW = min(max(st.WatchW, watchMinW), watchMaxW)
	// 176, the default before, cut a perpetual's last row of figures: a
	// height never dragged takes the one now.
	if st.WatchDetailH == 0 || st.WatchDetailH == 176 {
		st.WatchDetailH = d.WatchDetailH
	}
	st.WatchDetailH = min(max(st.WatchDetailH, detailMinH), detailMaxH)
	if st.Zoom != 0 {
		st.Zoom = min(max(st.Zoom, zoomSteps[0]), zoomSteps[len(zoomSteps)-1])
	}
	if st.TabWidth != 0 && !(st.TabWidth >= tabMinWidth && st.TabWidth <= 400) {
		st.TabWidth = 0
	}
	if st.WatermarkSize != 0 && !(st.WatermarkSize >= 16 && st.WatermarkSize <= 200) {
		st.WatermarkSize = 0
	}
}

// watermarkSize is the font size of the chart's watermark, unless the
// settings pick one of watermarkSizes.
const watermarkSize = 56

var watermarkSizes = []option{{"32", "32"}, {"44", "44"}, {"", "56"}, {"72", "72"}, {"96", "96"}, {"128", "128"}}

// zoomSteps are the zooms 放大 and 缩小 step through, as a browser's.
var zoomSteps = []float64{0.85, 0.9, 1.0, 1.1, 1.15, 1.25, 1.35, 1.5, 1.75, 2.0}

// zoomed is the next of zoomSteps from z, up for dir 1, down for -1, or
// back to 1 for 0.
func zoomed(z float64, dir int) float64 {
	if z == 0 {
		z = 1
	}
	switch {
	case dir > 0:
		for _, s := range zoomSteps {
			if s > z+0.001 {
				return s
			}
		}
		return zoomSteps[len(zoomSteps)-1]
	case dir < 0:
		for i := len(zoomSteps) - 1; i >= 0; i-- {
			if zoomSteps[i] < z-0.001 {
				return zoomSteps[i]
			}
		}
		return zoomSteps[0]
	}
	return 1
}

// zooms are zoomSteps as the settings' drop-down offers them.
var zooms = func() []option {
	var out []option
	for _, z := range zoomSteps {
		out = append(out, option{strconv.FormatFloat(z, 'f', -1, 64), strconv.Itoa(int(math.Round(z*100))) + "%"})
	}
	return out
}()

// colors sets the bars' colors as a quick scheme of the settings does:
// bodies up and down, borders and wicks edge or, unset, the bodies', and
// the labels and text as the bodies have them.
func (st *style) colors(up, down, edge hexColor) {
	st.Up, st.Down = up, down
	st.BorderUp, st.BorderDown, st.WickUp, st.WickDown = edge, edge, edge, edge
	st.Ink, st.InkUp, st.InkDown = "", hexColor{}, hexColor{}
}

// mono is 白涨黑跌: rising bars white, falling black, both edged in the
// theme's text color, which keeps the white ones on a white background and
// the black ones on a dark one; the labels, the legend and the moves keep
// the theme's green and red, which a glance reads faster than a sign.
func (st *style) mono(dark bool) {
	k := themePalette(dark)
	st.colors(hexColor(mygostyle.Hex("#ffffff")), hexColor(mygostyle.Hex("#000000")), hexColor(k.text))
	st.Ink, st.InkUp, st.InkDown = "custom", hexColor(k.up), hexColor(k.down)
}

// band is the stretch of a plot's height, as fractions from its top, that
// the candles take.
func (st style) band() (top, bottom float32) {
	top = float32(st.TopMargin / 100)
	return top, max(1-float32(st.BottomMargin/100), top+0.1)
}

// hexColor is a color as settings.json keeps it, "#rrggbb" or "#rrggbbaa";
// unset, it is "".
type hexColor mygostyle.Color

func (h hexColor) set() bool {
	return mygostyle.Color(h).IsSet() || h.R != 0 || h.G != 0 || h.B != 0 || h.A != 0
}

// or is the color, or def while it is unset.
func (h hexColor) or(def mygostyle.Color) mygostyle.Color {
	if !h.set() {
		return def
	}
	return mygostyle.Color(h)
}

func (h hexColor) MarshalText() ([]byte, error) {
	switch {
	case !h.set():
		return nil, nil
	case h.A == 255:
		return fmt.Appendf(nil, "#%02x%02x%02x", h.R, h.G, h.B), nil
	}
	return fmt.Appendf(nil, "#%02x%02x%02x%02x", h.R, h.G, h.B, h.A), nil
}

func (h *hexColor) UnmarshalText(b []byte) error {
	s := strings.TrimPrefix(string(b), "#")
	if s == "" {
		*h = hexColor{}
		return nil
	}
	if len(s) == 6 {
		s += "ff"
	}
	v, err := strconv.ParseUint(s, 16, 32)
	if err != nil || len(s) != 8 {
		return fmt.Errorf("color %q", b)
	}
	*h = hexColor(mygostyle.RGBA(uint8(v>>24), uint8(v>>16), uint8(v>>8), float32(uint8(v))/255))
	return nil
}

var zones = map[string]*time.Location{}

// loc is the zone the chart tells time in.
func (st style) loc() *time.Location {
	if st.Zone == "" {
		return time.Local
	}
	if l, ok := zones[st.Zone]; ok {
		return l
	}
	l, err := time.LoadLocation(st.Zone)
	if err != nil {
		l = time.Local
	}
	zones[st.Zone] = l
	return l
}

// breakLoc is the zone whose midnight begins a day for the day lines.
func (st style) breakLoc() *time.Location {
	if st.BreakZone == "utc" {
		return time.UTC
	}
	return st.loc()
}

var weekdays = [...]string{"日", "一", "二", "三", "四", "五", "六"}

// weekday is t's day of the week, short: 周一, Mon.
func weekday(t time.Time) string {
	if lang.English() {
		return t.Weekday().String()[:3]
	}
	return "周" + weekdays[t.Weekday()]
}

// crossTime is the full time of a bar ivMs long opening at ms, as the
// crosshair's label shows it.
func (st style) crossTime(ms, ivMs int64) string {
	t := time.UnixMilli(ms).In(st.loc())
	s := t.Format(st.DateFormat)
	if st.Weekday {
		s = weekday(t) + " " + s
	}
	switch {
	case ivMs < 60_000:
		s += " " + clockSecondsText(t, st.Clock12)
	case ivMs < 86_400_000:
		s += " " + clockText(t, st.Clock12)
	}
	return s
}

func clockText(t time.Time, twelve bool) string {
	switch {
	case !twelve:
		return t.Format("15:04")
	case lang.English():
		return t.Format("3:04 PM")
	case t.Hour() < 12:
		return "上午" + t.Format("3:04")
	}
	return "下午" + t.Format("3:04")
}

// clockSecondsText is clockText to the second: 15:04:05, or 下午3:04:05.
func clockSecondsText(t time.Time, twelve bool) string {
	if !twelve {
		return t.Format("15:04:05")
	}
	return strings.Replace(clockText(t, true), t.Format("3:04"), t.Format("3:04:05"), 1)
}

// applyTheme follows the theme setting. The tests swap it out: SetSource
// waits for a main loop the Tester does not have.
var applyTheme = func(key string) {
	src := mygo.ThemeSystem
	switch key {
	case "light":
		src = mygo.ThemeLight
	case "dark":
		src = mygo.ThemeDark
	}
	mygo.Theme.SetSource(src)
}

// option is one choice of a drop-down: what settings.json keeps, and what it reads.
type option struct{ key, label string }

var (
	inkModes    = []option{{"", "自动（太浅时换边框色）"}, {"body", "跟实体颜色"}, {"custom", "自定义"}}
	chartTypes  = []option{{"", "K线"}, {"hollow", "空心K线"}, {"heikin", "平均K线"}, {"renko", "砖形图"}, {"bars", "美国线"}, {"line", "折线"}, {"area", "面积"}, {"baseline", "基线"}, {"footprint", "足迹图"}}
	scaleModes  = []option{{"", "常规"}, {"percent", "百分比"}, {"log", "对数"}}
	buttonModes = []option{{"", "鼠标移到价格坐标上时显示"}, {"always", "总是显示"}, {"never", "总是隐藏"}}
	lastPrices  = []option{{"", "价格标签和价格线"}, {"value", "只显示价格标签"}, {"line", "只显示价格线"}, {"none", "隐藏"}}
	clocks      = []option{{"", "24 小时"}, {"12", "12 小时"}}
	themes      = []option{{"", "跟随系统"}, {"light", "浅色"}, {"dark", "深色"}}
	watchPlaces = []option{{"", "放在图表右边"}, {"bottom", "放在图表下方"}, {"hidden", "隐藏"}}
	crossStyles = []option{{"", "虚线"}, {"dotted", "点线"}, {"solid", "实线"}}
	lineWidths  = []option{{"1", "1 像素"}, {"2", "2 像素"}, {"3", "3 像素"}, {"4", "4 像素"}}
	textSizes   = []option{{"10", "10"}, {"11", "11"}, {"12", "12"}, {"13", "13"}, {"14", "14"}, {"15", "15"}, {"16", "16"}}
	timeZones   = []option{
		{"", "本机时区"}, {"UTC", "UTC"}, {"Asia/Shanghai", "上海"}, {"Asia/Tokyo", "东京"}, {"Asia/Singapore", "新加坡"},
		{"Europe/London", "伦敦"}, {"America/New_York", "纽约"}, {"America/Los_Angeles", "洛杉矶"},
	}
	precisions = func() []option {
		out := []option{{"-1", "默认（跟交易对）"}, {"0", "1"}}
		for d := 1; d <= 8; d++ {
			out = append(out, option{strconv.Itoa(d), "0." + strings.Repeat("0", d-1) + "1"})
		}
		return out
	}()
	dateFormats = func() []option {
		sample := time.Date(1997, 9, 29, 0, 0, 0, 0, time.UTC)
		var out []option
		for _, f := range []string{"2006-01-02", "2006/01/02", "2006年1月2日", "02/01/2006", "01/02/2006", "02.01.2006"} {
			out = append(out, option{f, sample.Format(f)})
		}
		return out
	}()
)

func labelOf(opts []option, key string) string {
	for _, o := range opts {
		if o.key == key {
			return o.label
		}
	}
	return opts[0].label
}
