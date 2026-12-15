package pine

import (
	"os"
	"slices"
	"strings"
	"testing"
)

const labelScript = `//@version=5
indicator("x", overlay = true, max_labels_count = 3)
var label last = na
lb = label.new(bar_index, high, str.tostring(close, format.mintick), style = label.style_label_up)
if close > 3
    label.delete(last)
last := lb
if close == 6
    lb.set_text("six")
    label.set_color(lb, color.red)
`

// Labels are kept from bar to bar till deleted, set by their functions and
// methods, the oldest going past max_labels_count; their text rounds to
// the tick with format.mintick.
func TestLabels(t *testing.T) {
	_, m := run(t, labelScript, closes(1, 2, 3, 4, 5, 6))
	got := m.Labels()
	var xs []int
	for _, lb := range got {
		xs = append(xs, lb.X)
	}
	// Bar 3's makes four, the oldest going; 3, 4 and 5 delete the one before.
	if !slices.Equal(xs, []int{1, 5}) {
		t.Fatalf("labels at bars %v", xs)
	}
	if got[1].Text != "six" || got[1].Color != float64(colors["red"]) || got[1].Y != 7 || got[1].Style != ShapeLabelUp || got[1].TextColor != float64(colors["black"]) {
		t.Fatalf("newest %+v", got[1])
	}
	if got[0].Text != "2.00" {
		t.Fatalf("oldest kept %+v", got[0])
	}
}

// The newest bar, run again as it changes, starts from the labels as they
// were before it: a tick does not leave a label of its own behind.
func TestLabelsRunAgain(t *testing.T) {
	s, err := Compile(labelScript)
	if err != nil {
		t.Fatal(err)
	}
	env := Env{IntervalMs: 3_600_000}
	bars := closes(1, 2, 3, 4, 5, 2)
	m := s.Run(nil, bars[:5], nil, 0, env)
	for _, c := range []float64{4, 5, 2} { // the newest bar ticking
		bars[5] = closes(0, 0, 0, 0, 0, c)[5]
		m = s.Run(m, bars, nil, 5, env)
	}
	whole := s.Run(nil, bars, nil, 0, env)
	if !slices.Equal(m.Labels(), whole.Labels()) {
		t.Fatalf("run again %+v\nrun whole %+v", m.Labels(), whole.Labels())
	}
}

// The Pivots High Low OpenBar ships labels each pivot with its price.
func TestPivotsLabels(t *testing.T) {
	src, err := os.ReadFile("../indicators/pivots.pine")
	if err != nil {
		t.Fatal(err)
	}
	cs := []float64{1, 2, 3, 2, 1, 2, 3, 4, 3, 2}
	s, err := Compile(string(src))
	if err != nil {
		t.Fatal(err)
	}
	m := s.Run(nil, closes(cs...), []float64{2, 2, 2, 2}, 0, Env{IntervalMs: 3_600_000, Tick: 0.1})
	if m.Err != nil {
		t.Fatal(m.Err)
	}
	got := m.Labels()
	if len(got) != 3 {
		t.Fatalf("labels %+v", got)
	}
	// The highs at bars 2 and 7, the low at 4, each pointing at it.
	want := map[int]struct {
		text  string
		style int
	}{2: {"4.0", ShapeLabelDown}, 4: {"0.0", ShapeLabelUp}, 7: {"5.0", ShapeLabelDown}}
	for _, lb := range got {
		w, ok := want[lb.X]
		if !ok || lb.Text != w.text || lb.Style != w.style {
			t.Fatalf("label %+v", lb)
		}
	}
}

const lineScript = `//@version=6
indicator("x", overlay = true, max_lines_count = 10)
var array<line> keep = array.new<line>()
l = line.new(bar_index - 1, low, bar_index, high, extend = extend.right, color = color.red, style = line.style_dashed, width = 2)
keep.push(l)
if keep.size() > 2
    old = keep.shift()
    old.delete()
plot(l.get_price(bar_index + 1), "next")
plot(array.size(line.all), "all")
`

// Lines are made, read and deleted, by functions and by methods: one taken
// from an array<line> too, whose kind shows only as the script runs.
func TestLines(t *testing.T) {
	_, m := run(t, lineScript, closes(1, 2, 3, 4, 5))
	got := m.Lines()
	if len(got) != 2 || got[0].X2 != 3 || got[1].X2 != 4 {
		t.Fatalf("lines %+v", got)
	}
	if l := got[1]; l.X1 != 3 || l.Y1 != 4 || l.Y2 != 6 || l.Extend != ExtendRight || l.Style != LineDashed || l.Width != 2 || l.Color != float64(colors["red"]) {
		t.Fatalf("newest %+v", l)
	}
	checkPlot(t, m, 0, 4, 5, 6, 7, 8) // high and two more of what it rises a bar
	checkPlot(t, m, 1, 1, 2, 2, 2, 2)
}

// A box is set by its setters, its text aligned as the script asks.
func TestBoxes(t *testing.T) {
	_, m := run(t, `//@version=6
indicator("x", overlay = true)
var box b = na
if bar_index == 1
    b := box.new(bar_index, high, bar_index + 2, low, bgcolor = color.new(color.green, 80), text = "zone", text_halign = text.align_left)
if bar_index == 3
    b.set_right(bar_index)
    box.set_text(b, "done")
plot(box.get_right(b))
`, closes(1, 2, 3, 4, 5))
	got := m.Boxes()
	if len(got) != 1 {
		t.Fatalf("boxes %+v", got)
	}
	if b := got[0]; b.Left != 1 || b.Right != 3 || b.Top != 3 || b.Bottom != 1 || b.Text != "done" || b.HAlign != AlignLeft ||
		b.VAlign != AlignCenter || b.Border != float64(colors["blue"]) || b.BorderWidth != 1 {
		t.Fatalf("box %+v", b)
	}
	checkPlot(t, m, 0, na, 3, 3, 3, 3)
}

// chart.point places labels and lines; a var keeps one from bar to bar,
// its fields read as p.price, and those nothing holds go as the bar ends.
func TestChartPoints(t *testing.T) {
	_, m := run(t, `//@version=6
indicator("x", overlay = true, max_lines_count = 1, max_labels_count = 1)
var chart.point start = na
if bar_index == 0
    start := chart.point.now(low)
p = chart.point.from_index(bar_index, high)
line.new(start, p, color = color.green)
label.new(chart.point.now(close), str.tostring(start.price), style = label.style_label_left)
plot(start.index)
`, closes(1, 2, 3, 4))
	ln, lb := m.Lines(), m.Labels()
	if len(ln) != 1 || ln[0].X1 != 0 || ln[0].Y1 != 0 || ln[0].X2 != 3 || ln[0].Y2 != 5 {
		t.Fatalf("lines %+v", ln)
	}
	if len(lb) != 1 || lb[0].X != 3 || lb[0].Y != 4 || lb[0].Text != "0" || lb[0].Style != LabelLeft {
		t.Fatalf("labels %+v", lb)
	}
	checkPlot(t, m, 0, 0, 0, 0, 0)
	if n := len(m.obj.points.byID); n != 1 {
		t.Fatalf("%d points kept", n)
	}
}

// The newest bar, run again as it changes, starts from the lines and the
// boxes as they were before it.
func TestObjectsRunAgain(t *testing.T) {
	src := lineScript + `
var box bx = na
if na(bx)
    bx := box.new(bar_index, high, bar_index, low)
bx.set_right(bar_index)
bx.set_top(math.max(bx.get_top(), high))
`
	s, err := Compile(src)
	if err != nil {
		t.Fatal(err)
	}
	env := Env{IntervalMs: 3_600_000}
	bars := closes(1, 2, 3, 4, 5, 2)
	m := s.Run(nil, bars[:5], nil, 0, env)
	for _, c := range []float64{4, 9, 2} {
		bars[5] = closes(0, 0, 0, 0, 0, c)[5]
		m = s.Run(m, bars, nil, 5, env)
	}
	whole := s.Run(nil, bars, nil, 0, env)
	if !slices.Equal(m.Lines(), whole.Lines()) || !slices.Equal(m.Boxes(), whole.Boxes()) {
		t.Fatalf("run again %+v %+v\nrun whole %+v %+v", m.Lines(), m.Boxes(), whole.Lines(), whole.Boxes())
	}
	if b := whole.Boxes(); len(b) != 1 || b[0].Top != 6 || b[0].Right != 5 {
		t.Fatalf("box %+v", b)
	}
}

// line(na), label(na) and the like are casts: no warning, and the variable
// takes the object made later, its methods working on it.
func TestObjectCasts(t *testing.T) {
	s, m := run(t, `//@version=6
indicator("x", overlay = true)
var line l = line(na)
var label lb = label(na)
var box b = box(na)
var linefill lf = linefill(na)
var polyline pl = polyline(na)
var chart.point p = chart.point(na)
if barstate.islast
    l := line.new(0, 1, 1, 2)
    l.set_y2(5)
plot(close)
`, closes(1, 2, 3))
	if len(s.Warnings) != 0 {
		t.Fatalf("casts warned: %v", s.Warnings)
	}
	if ls := m.Lines(); len(ls) != 1 || ls[0].Y2 != 5 {
		t.Fatalf("lines %+v", ls)
	}
}

// Ways of writing drawings that TradingView takes: none warns or fails.
func TestDrawingIdiomsCompileClean(t *testing.T) {
	for name, body := range map[string]string{
		"points na":    "var ln = line.new(na, na, xloc.bar_time, extend.right, color.blue)\nvar lb = label.new(na, \"hi\")",
		"points tuple": "pts() =>\n    [chart.point.now(high), chart.point.now(low)]\n[p1, p2] = pts()\nline.new(p1, p2, xloc.bar_index)",
		"underscore":   "_ = ta.sma(close, 10)\n_ = ta.ema(close, 20)",
		"shadowed":     "for line in line.all\n    line.delete(line)\nfor box in box.all\n    box.set_bgcolor(box, color.red)\n    box.set_border_width(2)",
	} {
		s, err := Compile("//@version=6\nindicator(\"x\", overlay = true)\n" + body + "\nplot(close)")
		if err != nil {
			t.Errorf("%s: %v", name, err)
		} else if len(s.Warnings) != 0 {
			t.Errorf("%s warned: %v", name, s.Warnings)
		}
	}
	// A method of the script's own given arguments it does not take says so,
	// not that OpenBar lacks line.stretch.
	_, err := Compile("//@version=6\nindicator(\"x\", overlay = true)\nmethod stretch(line this, int bars) =>\n    this.set_x2(bar_index + bars)\nvar ln = line.new(0, 1, 1, 1)\nln.stretch(5, 6)\nplot(close)")
	if err == nil || !strings.Contains(err.Error(), "方法 stretch 的参数") {
		t.Fatalf("method given too many arguments: %v", err)
	}
}

func TestLineFill(t *testing.T) {
	const src = `//@version=6
indicator("Channel", overlay = true)
var line upper = line.new(0, 5, 1, 5, extend = extend.right)
var line lower = line.new(0, 1, 1, 1, extend = extend.right)
var linefill original = linefill.new(upper, lower, color.red)
var linefill channel = linefill.new(lower, upper, color.blue)
original.set_color(color.yellow)
channel.set_color(color.green)
upper.set_y2(close)
if close == 8
    upper.delete()
if close == 9
    channel.delete()
plot(channel.get_line2().get_y2())
`
	s, err := Compile(src)
	if err != nil {
		t.Fatal(err)
	}
	if len(s.Warnings) != 0 {
		t.Fatalf("channel should compile without warnings: %v", s.Warnings)
	}
	bars := closes(6, 8)
	m := s.Run(nil, bars, nil, 0, Env{})
	checkPlot(t, m, 0, 6, nan)
	if fills := m.LineFills(); len(fills) != 0 {
		t.Fatalf("deleting a boundary left %v", fills)
	}
	bars[1].C = 9
	m = s.Run(m, bars, nil, 1, Env{})
	checkPlot(t, m, 0, 6, nan)
	if fills := m.LineFills(); len(fills) != 0 {
		t.Fatalf("deleting the fill left %v", fills)
	}
	bars[1].C = 7
	m = s.Run(m, bars, nil, 1, Env{})
	checkPlot(t, m, 0, 6, 7)
	if fills := m.LineFills(); len(fills) != 1 || fills[0].Second.Y2 != 7 || fills[0].Color != float64(colors["green"]) {
		t.Fatalf("expected one green fill following the amended line, got %v", fills)
	}
}

func TestDrawingCollections(t *testing.T) {
	s, m := run(t, `//@version=6
indicator("Drawings")
p1 = chart.point.from_index(0, 5)
p2 = chart.point.from_index(1, 6)
var line a = line.new(second_point = p2, first_point = p1)
var line b = line.new(na, p2)
b.set_first_point(chart.point.from_index(0, 2))
var box bx = box.new(bottom_right = p2, top_left = p1)
var label lb = label.new(p1)
line.set_tooltip(a, "line")
bx.set_tooltip("box")
var linefill f = linefill.new(line.all.get(0), b, color.red)
var linefill copy = linefill.copy(f)
f.delete()
plot(linefill.all.size())
plot(box.all.size() + label.all.size())
if barstate.islast
    line.all.first().delete()
plot(line.all.size())
plot(linefill.all.size())
`, closes(5, 6))
	if len(s.Warnings) != 0 {
		t.Fatalf("drawing warnings: %v", s.Warnings)
	}
	checkPlot(t, m, 0, 1, 1)
	checkPlot(t, m, 1, 2, 2)
	checkPlot(t, m, 2, 2, 1)
	checkPlot(t, m, 3, 1, 0)
	if lines := m.Lines(); len(lines) != 1 || lines[0].Y1 != 2 || lines[0].Y2 != 6 {
		t.Fatalf("line made with na and second point: %+v", lines)
	}
}

func TestPolylineCollection(t *testing.T) {
	for _, decl := range []string{`indicator("Curve", max_polylines_count = 2)`, `strategy("Curve", max_polylines_count = 2)`} {
		s, m := run(t, "//@version=6\n"+decl+`
points = array.from(chart.point.from_index(0, 1), chart.point.from_index(1, close))
polyline pl = polyline.new(points, curved = true)
if close == 4
    polyline.all.first().delete()
plot(polyline.all.size())
`, closes(2, 3, 5, 4))
		if len(s.Warnings) != 0 {
			t.Fatalf("polyline warnings: %v", s.Warnings)
		}
		checkPlot(t, m, 0, 1, 2, 2, 1)
		bars := closes(2, 3, 5, 6)
		m = s.Run(m, bars, nil, 3, Env{})
		checkPlot(t, m, 0, 1, 2, 2, 2)
	}
}

// A method called on what a call gives, as keep.shift().delete(), runs.
func TestChainedMethods(t *testing.T) {
	_, m := run(t, strings.Replace(lineScript, "    old = keep.shift()\n    old.delete()\n", "    keep.shift().delete()\n", 1), closes(1, 2, 3, 4, 5))
	if got := m.Lines(); len(got) != 2 || got[0].X2 != 3 {
		t.Fatalf("lines %+v", got)
	}
	_, m = run(t, `//@version=6
indicator("x")
p = chart.point.now(high).copy()
plot(p.index)
plot(p.price)
`, closes(1, 2))
	checkPlot(t, m, 0, 0, 1)
	checkPlot(t, m, 1, 2, 3)
}

// Drawings made with na, as LuxAlgo's order blocks are, are there to be
// placed later: they show once placed, and not before.
func TestDrawingsPlacedLater(t *testing.T) {
	_, m := run(t, `//@version=5
indicator("x", overlay = true)
var b = box.new(na, na, na, na, xloc = xloc.bar_time, extend = extend.right)
var l = label.new(na, na, "later")
var never = line.new(na, na, na, na)
if barstate.islast
    b.set_top_left_point(chart.point.new(time[2], na, high))
    b.set_bottom_right_point(chart.point.new(time, na, low))
    l.set_xy(bar_index, close)
`, closes(1, 2, 3, 4, 5))
	if got := m.Boxes(); len(got) != 1 || got[0].Left != 2 || got[0].Right != 4 || got[0].Extend != ExtendRight {
		t.Errorf("boxes %+v", got)
	}
	if got := m.Labels(); len(got) != 1 || got[0].X != 4 || got[0].Text != "later" {
		t.Errorf("labels %+v", got)
	}
	if got := m.Lines(); len(got) != 0 {
		t.Errorf("lines %+v", got)
	}
}

// Sizes and styles are text, as in TradingView: a script keeps them in
// constants of its own, an input's options and string fields, and the
// drawings read them back. input() takes its kind from its default, a
// color or a bool as written or kept in a constant.
func TestStylesAreText(t *testing.T) {
	s, m := run(t, `//@version=5
indicator("x", overlay = true)
TINY = size.tiny
SMALL = size.small
DASHED = line.style_dashed
sz = input.string(SMALL, "Size", options = [TINY, SMALL])
GREEN = #089981
up = input(GREEN, "Up")
show = input(true, "Show")
type mark
    string style = line.style_dotted
isDashed(string style) => style == DASHED ? 1 : 0
if barstate.islast
    label.new(bar_index, close, "x", size = sz)
    line.new(bar_index - 1, close, bar_index, close, style = mark.new().style)
plot(isDashed(DASHED))
plot(isDashed(line.style_solid))
`, closes(1, 2, 3))
	if in := s.Inputs[0]; len(in.Options) != 2 || in.Options[0] != "tiny" || in.Options[1] != "small" || in.Def != 1 {
		t.Errorf("input %+v", in)
	}
	if k := []string{s.Inputs[1].Kind, s.Inputs[2].Kind}; k[0] != "color" || k[1] != "bool" {
		t.Errorf("input() of a color and a bool: %v", k)
	}
	if got := m.Labels(); len(got) != 1 || got[0].Size != 2 {
		t.Errorf("labels %+v", got)
	}
	if got := m.Lines(); len(got) != 1 || got[0].Style != LineDotted {
		t.Errorf("lines %+v", got)
	}
	checkPlot(t, m, 0, 1, 1, 1)
	checkPlot(t, m, 1, 0, 0, 0)
}

func TestPaneTextPrice(t *testing.T) {
	_, m := run(t, `//@version=6
indicator("Letters", overlay = false)
if barstate.islast
    label.new(bar_index, 85, "H", style = label.style_none)
`, closes(40, 60))
	labels := m.Labels()
	if len(labels) != 1 {
		t.Fatalf("labels: %+v", labels)
	}
	lb := labels[0]
	if lb.Overlay || lb.Style != LabelNone || lb.YLoc != LocAbsolute || lb.X != 1 || lb.Y != 85 || lb.Text != "H" {
		t.Fatalf("pane text anchor: %+v", lb)
	}
}
