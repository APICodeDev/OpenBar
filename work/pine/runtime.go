package pine

import (
	"strconv"
	"strings"
)

// LogEntry is what log.info, log.warning or log.error wrote, on a bar.
type LogEntry struct {
	Bar   int
	Level string // "info", "warning" or "error"
	Msg   string
}

// maxLogs are the newest log entries a run keeps.
const maxLogs = 500

// formatText is format with {0}, {1}… put in for args, as str.format.
func formatText(m *Machine, format string, args []cx) string {
	var b strings.Builder
	for {
		open := strings.IndexByte(format, '{')
		end := strings.IndexByte(format[open+1:], '}')
		if open < 0 || end < 0 {
			b.WriteString(format)
			return b.String()
		}
		end += open + 1
		b.WriteString(format[:open])
		b.WriteString(placeholderText(m, format[open:end+1], args))
		format = format[end+1:]
	}
}

// placeholderText is what {index}, {index,number} or {index,number,style}
// stands for, as it is where the index is no argument's. The other types
// (date, time, choice) write the value as {index} does.
func placeholderText(m *Machine, ph string, args []cx) string {
	parts := strings.SplitN(ph[1:len(ph)-1], ",", 3)
	j, err := strconv.Atoi(strings.TrimSpace(parts[0]))
	if err != nil || j < 0 || j >= len(args) {
		return ph
	}
	switch v := args[j]; v.k {
	case kStr:
		return v.s(m)
	case kFloat:
		if len(parts) == 1 || strings.TrimSpace(parts[1]) != "number" {
			return numText(v.f(m))
		}
		style := ""
		if len(parts) == 3 {
			style = strings.TrimSpace(parts[2])
		}
		if named, ok := messageStyles[style]; ok {
			style = named
		}
		return patternText(v.f(m), style)
	}
	return ""
}

func init() {
	builtinFuncs["runtime.error"] = &bfn{params: []string{"message"}, compile: func(c *compiler, a []cx, x *callX) (cx, error) {
		if !given(a[0]) || a[0].k != kStr {
			return cx{}, errAt(x.t, "runtime.error 要一段文字，说出了什么错")
		}
		msg := a[0].s
		return cx{k: kVoid, f: func(m *Machine) float64 {
			panic(&RunError{Bar: m.i, Msg: msg(m)})
		}}, nil
	}}
	for _, level := range []string{"info", "warning", "error"} {
		builtinFuncs["log."+level] = &bfn{params: []string{"message", "arg…"}, compile: func(c *compiler, a []cx, x *callX) (cx, error) {
			if !given(a[0]) || a[0].k != kStr {
				return cx{}, errAt(x.t, "%s 的第一个参数要是文字", x.fn)
			}
			format, args := a[0].s, a[1:]
			return cx{k: kVoid, f: func(m *Machine) float64 {
				m.Logs = append(m.Logs, LogEntry{Bar: m.i, Level: level, Msg: formatText(m, format(m), args)})
				if len(m.Logs) > maxLogs {
					m.Logs = m.Logs[len(m.Logs)-maxLogs:]
				}
				return nan
			}}, nil
		}}
	}
}
