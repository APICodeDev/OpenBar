package pine

import (
	"math"
	"os"
	"strings"
	"testing"
)

func confirmedChanScript(t testing.TB) *Script {
	t.Helper()
	data, err := os.ReadFile("../indicators/chan.pine")
	if err != nil {
		t.Fatal(err)
	}
	src := strings.Replace(string(data), "showFx = input.bool(false", "showFx = input.bool(true", 1) + "\nplot(request.security(syminfo.tickerid, '240', ta.ema(close, 20)[1], lookahead=barmerge.lookahead_on))\n"
	s, err := Compile(src)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestConfirmedChan(t *testing.T) {
	s := confirmedChanScript(t)
	bars := testBars(3000)
	env := Env{Period: "60", IntervalMs: 3600000}
	m := s.Run(nil, bars, nil, 0, env)
	if m.Err != nil {
		t.Fatal(m.Err)
	}
	t.Log("lines", len(m.Lines()), "labels", len(m.Labels()), "sweeps", m.marks.epoch)
	for i := 0; i < 4; i++ {
		bars[2999].C += 0.05
		m = s.Run(m, bars, nil, 2999, env)
		compareMachines(t, m, s.Run(nil, bars, nil, 0, env))
		t.Log("replayed bars", 3000-m.lastFrom, "EMA", m.Plots[len(m.Plots)-1][2999])
	}
}

func BenchmarkConfirmedChan(b *testing.B) {
	for _, mode := range []string{"history", "tick"} {
		b.Run(mode, func(b *testing.B) {
			s := confirmedChanScript(b)
			bars := testBars(3000)
			env := Env{Period: "60", IntervalMs: 3600000}
			m := s.Run(nil, bars, nil, 0, env)
			if m.Err != nil {
				b.Fatal(m.Err)
			}
			c := bars[2999].C
			delta := 0.05
			for b.Loop() {
				delta = -delta
				bars[2999].C = c + delta
				if mode == "history" {
					m = s.Run(nil, bars, nil, 0, env)
				} else {
					m = s.Run(m, bars, nil, 2999, env)
				}
				if m.Err != nil {
					b.Fatal(m.Err)
				}
			}
			if len(m.Lines()) == 0 || len(m.Labels()) == 0 || math.IsNaN(m.Plots[len(m.Plots)-1][2999]) {
				b.Fatal("missing output")
			}
			b.ReportMetric(float64(3000-m.lastFrom), "bars/op")
		})
	}
}
