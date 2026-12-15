package pine

import (
	"fmt"
	"testing"
)

func TestConfirmedSecurityLive(t *testing.T) {
	for _, expression := range []string{
		"ta.ema(close, 20)[1]",
		"[ta.ema(close, 20)[1], close[2]]",
		"close[1.9]",
	} {
		t.Run(expression, func(t *testing.T) {
			plot := "plot(value)"
			decl := "value"
			if expression[0] == '[' {
				decl, plot = "[value, second]", "plot(value)\nplot(second)"
			}
			s, err := Compile(fmt.Sprintf("//@version=6\nindicator('confirmed')\n%s = request.security(syminfo.tickerid, '60', %s, lookahead=barmerge.lookahead_on)\n%s", decl, expression, plot))
			if err != nil {
				t.Fatal(err)
			}
			bars := testBars(265)
			env := Env{Period: "5", IntervalMs: 300000}
			for i := range bars {
				bars[i].T = int64(i) * env.IntervalMs
			}
			var m *Machine
			for n := 258; n <= len(bars); n++ {
				for _, closed := range []bool{false, true} {
					wantFrom := 0
					if m != nil {
						wantFrom = m.n - 1
					}
					env.LastClosed = closed
					bars[n-1].C += .125
					m = s.Run(m, bars[:n], nil, 0, env)
					compareMachines(t, m, s.Run(nil, bars[:n], nil, 0, env))
					if m.lastFrom != wantFrom {
						t.Fatalf("confirmed request replayed history from %d on %d bars", m.lastFrom, n)
					}
				}
			}
		})
	}
}

func TestDevelopingSecurityStillRepaints(t *testing.T) {
	for _, expression := range []string{
		"close", "close[0]", "close[0.9]",
		"[close[1], close]",
		"request.security(syminfo.tickerid, '240', close, lookahead=barmerge.lookahead_on)[1]",
	} {
		t.Run(expression, func(t *testing.T) {
			decl, plot := "value", "plot(value)"
			if expression[0] == '[' {
				decl, plot = "[value, second]", "plot(value)\nplot(second)"
			}
			s, err := Compile(fmt.Sprintf("//@version=6\nindicator('developing')\n%s = request.security(syminfo.tickerid, '60', %s, lookahead=barmerge.lookahead_on)\n%s", decl, expression, plot))
			if err != nil {
				t.Fatal(err)
			}
			bars := testBars(263)
			env := Env{Period: "5", IntervalMs: 300000}
			for i := range bars {
				bars[i].T = int64(i) * env.IntervalMs
			}
			m := s.Run(nil, bars, nil, 0, env)
			bars[len(bars)-1].C += 100
			m = s.Run(m, bars, nil, len(bars)-1, env)
			compareMachines(t, m, s.Run(nil, bars, nil, 0, env))
			if m.lastFrom != 0 {
				t.Fatal("developing request did not repaint history")
			}
		})
	}
}
