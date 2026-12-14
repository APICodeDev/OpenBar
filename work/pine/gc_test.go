package pine

import (
	"fmt"
	"math/bits"
	"testing"
)

func TestSweepAmortizesHistory(t *testing.T) {
	for _, n := range []int{256, 2048, 8192} {
		t.Run(fmt.Sprint(n), func(t *testing.T) {
			m := &Machine{s: &Script{arrSlots: []int{0}}, n: n, regs: make([]float64, 1)}
			m.arrs.byID = make(map[int][]float64)
			root := m.newArray(nil, true)
			m.regs[0] = root
			typ := &udt{fields: []*udtField{
				{ref: ref{arr: true}, at: 0},
				{ref: ref{obj: objPoint}, at: 1},
			}}
			collections, scanned := 0, 0
			for i := range n {
				m.i = i
				a := m.newArray([]float64{float64(i)}, false)
				p := m.addPoint(point{price: float64(i)})
				o := m.addInst(inst{t: typ, nums: []float64{a, p}})
				store(m, root, append(m.array(root), o))
				size := len(m.arrs.byID) + len(m.obj.points.byID) + len(m.obj.udts.byID)
				epoch := m.marks.epoch
				m.sweep()
				if m.marks.epoch != epoch {
					collections++
					scanned += size
				}
			}
			objects := 3*n + 1
			t.Logf("bars=%d collections=%d scanned=%d retained=%d", n, collections, scanned, objects)
			if collections > 2*bits.Len(uint(objects))+4 {
				t.Errorf("%d full collections for %d bars", collections, n)
			}
			if scanned > 8*objects {
				t.Errorf("scanned %d objects, want at most %d", scanned, 8*objects)
			}
			if len(m.arrs.byID) != n+1 || len(m.obj.points.byID) != n || len(m.obj.udts.byID) != n {
				t.Fatalf("reachable graph lost: arrays=%d points=%d udts=%d", len(m.arrs.byID), len(m.obj.points.byID), len(m.obj.udts.byID))
			}
		})
	}
}

func TestReachArrayMarksOncePerEpoch(t *testing.T) {
	m := &Machine{}
	m.arrs.byID = make(map[int][]float64)
	p := m.addPoint(point{price: 1})
	a := m.newArray([]float64{p}, true)
	r := reach{m: m, epoch: 1, arrs: make(map[int]uint64), objs: make(map[int]uint64)}
	r.arr(a)
	if r.objs[int(p)] != r.epoch {
		t.Fatal("array element was not reached")
	}
	// A marked array is a completed visit. Its elements wait for the next epoch.
	q := m.addPoint(point{price: 2})
	store(m, a, append(m.array(a), q))
	r.arr(a)
	if r.objs[int(q)] == r.epoch {
		t.Fatal("shared array was traversed twice in one epoch")
	}
	r.epoch++
	r.arr(a)
	if r.objs[int(q)] != r.epoch {
		t.Fatal("array was not traversed in the next epoch")
	}
}

func TestSweepUnchangedHistoryAndFinalRootChange(t *testing.T) {
	const n = 4096
	m := &Machine{s: &Script{arrSlots: []int{0}}, n: n, regs: make([]float64, 1)}
	m.arrs.byID = make(map[int][]float64)
	m.regs[0] = m.newArray([]float64{1}, false)
	m.sweep()
	epoch := m.marks.epoch
	for i := 1; i < n-1; i++ {
		m.i = i
		m.sweep()
	}
	if m.marks.epoch != epoch {
		t.Fatal("unchanged historical graph was collected again")
	}
	m.i = n - 1
	m.regs[0] = nan
	m.sweep()
	if m.marks.epoch != epoch+1 || len(m.arrs.byID) != 0 || len(m.marks.arrs) != 0 {
		t.Fatal("last bar did not collect the removed root without new allocations")
	}
}

func TestSweepShrinksAfterDroppingRoots(t *testing.T) {
	m := &Machine{s: &Script{arrSlots: []int{0}}, n: 1024, regs: make([]float64, 1)}
	m.arrs.byID = make(map[int][]float64)
	root := m.newArray(nil, true)
	m.regs[0] = root
	for i := range 256 {
		p := m.addPoint(point{price: float64(i)})
		store(m, root, append(m.array(root), p))
	}
	m.sweep()
	store(m, root, nil)
	collections, peak := 0, 0
	for i := 1; i < m.n; i++ {
		m.i = i
		m.addPoint(point{price: float64(i)})
		size := len(m.arrs.byID) + len(m.obj.points.byID)
		peak = max(peak, size)
		if collections == 0 && size > 257+128 || collections > 0 && size > 1+64 {
			t.Fatalf("garbage exceeded the previous live set's budget: %d", size)
		}
		epoch := m.marks.epoch
		m.sweep()
		if m.marks.epoch != epoch {
			collections++
			if len(m.obj.points.byID) != 0 || len(m.marks.objs) != 0 {
				t.Fatal("removed points or their marks survived collection")
			}
		}
	}
	t.Logf("dropped 256 roots: peak objects=%d collections=%d", peak, collections)
	if collections < 2 {
		t.Fatal("collection threshold did not shrink after dropping roots")
	}
}

func TestSweepTemporaryObjectsBounded(t *testing.T) {
	const n = 10000
	m := &Machine{s: &Script{objSlots: []int{0}}, n: n, regs: make([]float64, 1)}
	m.arrs.byID = make(map[int][]float64)
	typ := &udt{fields: []*udtField{
		{ref: ref{arr: true}, at: 0},
		{ref: ref{obj: objPoint}, at: 1},
	}}
	peak, peakValues := 0, 0
	for i := range n {
		m.i = i
		a := m.newArray(make([]float64, 128), false)
		p := m.addPoint(point{price: float64(i)})
		m.regs[0] = m.addInst(inst{t: typ, nums: []float64{a, p}})
		m.sweep()
		retained := len(m.arrs.byID) + len(m.obj.points.byID) + len(m.obj.udts.byID)
		peak = max(peak, retained)
		values := 0
		for _, a := range m.arrs.byID {
			values += cap(a)
		}
		peakValues = max(peakValues, values)
		if retained > 3+64 || values > 23*128 {
			t.Fatalf("temporary objects grew at bar %d: objects=%d array values=%d", i, retained, values)
		}
	}
	t.Logf("peak retained objects=%d array payload bytes=%d", peak, peakValues*8)
	if len(m.arrs.byID) != 1 || len(m.obj.points.byID) != 1 || len(m.obj.udts.byID) != 1 {
		t.Fatal("last bar did not collect every unreachable object")
	}
}

func TestSweepCyclesAndRemovedReferences(t *testing.T) {
	_, m := run(t, `//@version=6
indicator("gc")
type node
    array<node> links
    chart.point p

var nodes = array.new<node>()
if bar_index == 0
    shared = array.new<node>()
    a = node.new(shared, chart.point.now(close))
    b = node.new(shared, chart.point.now(close + 1))
    shared.push(a)
    shared.push(b)
    nodes.push(a)
    nodes.push(b)
if bar_index == 1
    nodes.remove(0)
plot(nodes.size())
plot(nodes.size() > 0 ? nodes.first().links.size() : 0)
if barstate.islast
    nodes.clear()
`, closes(1, 2, 3, 4))
	checkPlot(t, m, 0, 2, 1, 1, 1)
	checkPlot(t, m, 1, 2, 2, 2, 2)
	if len(m.arrs.byID) != 1 || len(m.obj.udts.byID) != 0 || len(m.obj.points.byID) != 0 {
		t.Fatalf("unreachable cycle retained: arrays=%d udts=%d points=%d", len(m.arrs.byID), len(m.obj.udts.byID), len(m.obj.points.byID))
	}
}

func TestSweepLastBarRollback(t *testing.T) {
	const src = `//@version=6
indicator("gc rollback")
type node
    array<float> values
    chart.point p

var nodes = array.new<node>()
nodes.push(node.new(array.from(close), chart.point.now(close)))
if close < 0
    nodes.clear()
float total = 0
for item in nodes
    total += item.values.first() + item.p.price
plot(total)
plot(nodes.size())
`
	s, err := Compile(src)
	if err != nil {
		t.Fatal(err)
	}
	bars := testBars(150)
	m := s.Run(nil, bars, nil, 0, Env{})
	for _, close := range []float64{-1, 7, -2, 9} {
		bars[len(bars)-1].C = close
		m = s.Run(m, bars, nil, len(bars)-1, Env{})
		if m.Err != nil {
			t.Fatal(m.Err)
		}
		if m.lastFrom != len(bars)-1 {
			t.Fatalf("test missed rollback: started at %d", m.lastFrom)
		}
		whole := s.Run(nil, bars, nil, 0, Env{})
		if whole.Err != nil {
			t.Fatal(whole.Err)
		}
		for j := range whole.Plots {
			checkPlot(t, m, j, whole.Plots[j]...)
		}
		if len(m.arrs.byID) != len(whole.arrs.byID) || len(m.obj.points.byID) != len(whole.obj.points.byID) || len(m.obj.udts.byID) != len(whole.obj.udts.byID) {
			t.Fatal("rollback retained different objects from a full run")
		}
	}
	// Reprocess the previous last bar as history after restoring its checkpoint.
	bars = append(bars, testBars(151)[150])
	m = s.Run(m, bars, nil, 149, Env{})
	whole := s.Run(nil, bars, nil, 0, Env{})
	if m.Err != nil || whole.Err != nil {
		t.Fatalf("append: incremental=%v full=%v", m.Err, whole.Err)
	}
	for j := range whole.Plots {
		checkPlot(t, m, j, whole.Plots[j]...)
	}
}
