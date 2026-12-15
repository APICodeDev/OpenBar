package main

import (
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo"
	mygostyle "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"candle/lang"
	"candle/pine"
)

// The editor of the user's scripts: Pine highlighted, worked out as it is
// typed, its errors underlined and told of with their line.

type scriptEditor struct {
	key      string // the script edited; "" for a new one
	st       *editor.State
	ver      uint64
	err      string // why it does not run, with the line
	script   *pine.Script
	saved    string    // what the file holds, to tell unsaved changes
	armed    time.Time // when 取消 or 删除 asked to be clicked again
	arming   string    // which
	message  string    // what the last save did
	fromList bool      // opened from the indicator list, which it goes back to as it closes
}

// openEditor opens the script keyed key, or a new one holding src.
func (a *application) openEditor(key, src string) {
	defer a.publishUI()
	if k := customs[key]; k != nil && k.custom != "" {
		data, err := os.ReadFile(k.custom)
		if err != nil {
			a.notify(lang.F("读不了 %s：%s", filepath.Base(k.custom), err.Error()), "")
			return
		}
		src = string(data)
	} else {
		key = ""
	}
	buf := editor.NewBuffer(src)
	buf.SetLanguage(pineLanguage)
	ed := &scriptEditor{key: key, saved: src, ver: ^uint64(0)}
	if key == "" {
		ed.saved = ""
	}
	ed.st = &editor.State{Buffer: buf, Label: lang.T("Pine 代码"), TabSize: 4, Indent: editor.IndentSpaces, SoftWrap: true, NoScrollPastEnd: true}
	ed.st.OnCompletion = func(r editor.CompletionRequest) { ed.st.ShowCompletions(r.Offset-len(r.Prefix), completions(r.Prefix)) }
	ed.fromList = a.indList
	a.ed, a.indList = ed, false
}

// leaveEditor closes the editor, back to the indicator list when it was
// opened from there.
func (a *application) leaveEditor() {
	defer a.publishUI()
	if a.ed != nil {
		a.indList = a.ed.fromList
	}
	a.ed = nil
}

func (a *application) closeEditor(force bool) {
	defer a.publishUI()
	ed := a.ed
	if ed == nil {
		return
	}
	if !force && ed.st.Buffer.String() != ed.saved && !(ed.arming == "cancel" && a.chartTime().Sub(ed.armed) < 4*time.Second) {
		a.armEditor(ed, "cancel")
		return
	}
	a.leaveEditor()
}

// armEditor keeps the confirmation visible for four seconds or until another action replaces it.
func (a *application) armEditor(ed *scriptEditor, action string) {
	now := a.chartTime()
	ed.arming, ed.armed = action, now
	a.publishUI()
	if a.chartContext != nil {
		a.chartContext.After(4*time.Second, func() {
			if a.ed == ed && ed.arming == action && ed.armed == now {
				ed.arming = ""
				a.publishUI()
			}
		})
	}
}

// check compiles the text when it changed.
func (ed *scriptEditor) check() {
	v := ed.st.Buffer.Version()
	if v == ed.ver {
		return
	}
	ed.ver = v
	src := ed.st.Buffer.String()
	s, err := pine.Compile(src)
	ed.script, ed.err = s, ""
	var diags []editor.Diagnostic
	if err != nil {
		ed.err = errorText(src, err)
		if e, ok := err.(*pine.Error); ok {
			diags = append(diags, editor.Diagnostic{Start: e.Start, End: max(e.End, e.Start+1), Severity: editor.SeverityError, Message: e.Msg})
		}
	} else {
		for _, w := range s.Warnings {
			diags = append(diags, editor.Diagnostic{Start: w.Start, End: max(w.End, w.Start+1), Severity: editor.SeverityWarning, Message: w.Msg})
		}
	}
	ed.st.SetDiagnostics(v, diags)
}

func (a *application) editorDialog(t *ui.Theme, k palette) {
	c := ui.Current()
	ed := a.ed
	if ed == nil {
		return
	}
	ed.check()
	open := true
	size := c.Size()
	title := lang.T("新建指标")
	if kind := customs[ed.key]; kind != nil {
		title = lang.F("编辑指标 · %s", filepath.Base(kind.custom))
	}
	dialogBase(&open, func(backdrop, panel ui.Element) {
		backdrop.Style(mygostyle.Background(mygostyle.RGBA(0, 0, 0, 0.45)))

		panel.Style(mygostyle.Width(func() float32 { return min(980, size.Get().Width-60) })).Style(mygostyle.Height(func() float32 { return min(760, size.Get().Height-40) })).Style(mygostyle.Radius(10), mygostyle.Background(k.bg), mygostyle.BorderWidth(1), mygostyle.BorderColor(k.line), mygostyle.Shadow(mygostyle.BoxShadow{Y: 12, Blur: 40, Color: mygostyle.RGBA(0, 0, 0, 0.35)})).Label(title)
		ui.Column().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Height(mygostyle.Fill)).Children(func() {
			dialogHeader(t, k, title, "关闭编辑器", func() { a.closeEditor(false) })
			ui.Box().Style(mygostyle.Grow(1), mygostyle.MinHeight(0), mygostyle.Margin(0, 16), mygostyle.Radius(6), mygostyle.BorderWidth(1), mygostyle.BorderColor(k.line), mygostyle.Overflow(mygostyle.Clip)).Children(func() {
				editor.View(ed.st).Style(mygostyle.Width(mygostyle.Fill), mygostyle.Height(mygostyle.Fill))
			})
			state := modelValue(a, func() [3]string { return [3]string{ed.key, ed.message, ed.arming} })
			ui.Dynamic(func() { ed.st.Version(); state.Get(); ed.check(); a.editorStatus(t, k, ed); a.editorButtons(t, k, ed) })
		})
	}, func() { a.closeEditor(false); open = a.ed != nil })
	if !open {
		a.closeEditor(false)
	}

}

func (a *application) editorStatus(t *ui.Theme, k palette, ed *scriptEditor) {
	ui.Row().Style(mygostyle.Width(mygostyle.Fill), mygostyle.MinHeight(34), mygostyle.Padding(8, 20, 0, 20), mygostyle.Gap(8), mygostyle.Align(mygostyle.Center)).Children(func() {
		switch {
		case ed.err != "":
			ui.Text(ed.err).Style(mygostyle.FontSize(12), mygostyle.TextColor(k.down), mygostyle.Grow(1), mygostyle.MinWidth(0))
		case ed.script != nil:
			s := ed.script
			where := lang.T("画在 K 线上")
			if !s.Overlay {
				where = lang.T("画在 K 线下方单独一栏")
			}
			text := lang.F("能运行 · %s", where)
			if n := len(s.Inputs); n > 0 {
				text += " · " + lang.F("%d 个参数", n)
			}
			if len(s.Warnings) > 0 {
				text += " · " + errorText(s.Source(), s.Warnings[0])
			}
			if n := len(s.Warnings) - 1; n > 0 {
				text += lang.F("（还有 %d 条提示）", n)
			}
			ui.Text(text).Style(mygostyle.FontSize(12), mygostyle.TextColor(t.TextMuted), mygostyle.Grow(1), mygostyle.MinWidth(0))
		}
		if ed.message != "" {
			ui.Text(ed.message).Style(mygostyle.FontSize(12), mygostyle.TextColor(k.accent), mygostyle.NoShrink(true))
		}
	})
}

func itoa(n int) string { return strconv.Itoa(n) }

func (a *application) editorButtons(t *ui.Theme, k palette, ed *scriptEditor) {
	kind := customs[ed.key]
	onChart := false
	for _, ind := range a.indicators { // the active chart's: 保存并加到图上 adds it there
		onChart = onChart || ind.Kind == ed.key && ed.key != ""
	}
	armed := func(what string) bool { return ed.arming == what && a.chartTime().Sub(ed.armed) < 4*time.Second }
	ui.Row().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Height(64), mygostyle.NoShrink(true), mygostyle.Padding(0, 20), mygostyle.Gap(10), mygostyle.Align(mygostyle.Center)).Children(func() {
		if kind != nil {
			del := lang.T("删除")
			if armed("delete") {
				del = lang.T("再点一次删除")
			}
			b := ui.Button(del).Label(lang.T("删除指标"))
			if armed("delete") {
				b.Style(mygostyle.TextColor(k.down))
			}
			b.OnClick(func() {
				if armed("delete") {
					key := ed.key
					if err := a.deleteScript(key); err != nil {
						ed.message = lang.F("没删掉：%s", err.Error())
						return
					}
					a.leaveEditor()
				} else {
					a.armEditor(ed, "delete")
				}
			})
			ui.Button(lang.T("在文件夹中显示")).OnClick(func() {
				showInFolder(kind.custom)
			})
		}
		ui.Box().Style(mygostyle.Grow(1))
		cancel := lang.T("取消")
		if armed("cancel") {
			cancel = lang.T("放弃修改")
		}
		ui.Button(cancel).OnClick(func() {
			a.closeEditor(armed("cancel"))
		})
		save := func(add bool) {
			defer a.publishUI()
			src := ed.st.Buffer.String()
			key, err := a.saveScript(ed.key, src)
			if err != nil {
				ed.message = lang.F("没存上：%s", err.Error())
				return
			}
			ed.key, ed.saved = key, src
			k, _ := kindOf(key)
			ed.message = lang.F("已保存到 %s", filepath.Base(k.custom))
			if add {
				if !onChart && k.broken == "" {
					a.addIndicator(k)
				}
				a.leaveEditor()
			}
		}
		ui.Button(lang.T("保存")).Label(lang.T("保存指标")).OnClick(func() {
			save(false)
		})
		if ed.err == "" {
			label := lang.T("保存并加到图上")
			if onChart {
				label = lang.T("保存并关闭")
			}
			ui.PrimaryButton(label).OnClick(func() {
				save(true)
			})
		}
	})
}

var showInFolder = func(path string) { mygo.Shell.ShowItemInFolder(path) }

// completions are the built-in names that start as prefix does.
func completions(prefix string) []editor.Completion {
	if prefix == "" {
		return nil
	}
	var out []editor.Completion
	for _, n := range pineNames() {
		if !strings.HasPrefix(n, prefix) {
			continue
		}
		c := editor.Completion{Label: n, Kind: editor.CompletionVariable}
		if strings.HasSuffix(n, "(") {
			c.Label, c.Kind, c.Insert = strings.TrimSuffix(n, "("), editor.CompletionFunction, strings.TrimSuffix(n, "(")
		}
		out = append(out, c)
		if len(out) == 60 {
			break
		}
	}
	return out
}

var pineNames = func() func() []string {
	var names []string
	return func() []string {
		if names == nil {
			names = append(pine.Names(), "indicator(", "plot(", "hline(", "fill(", "bgcolor(", "plotshape(", "plotchar(")
		}
		return names
	}
}()

// The language: Pine Script's words, highlighted.

var (
	pineKeywords = map[string]bool{"if": true, "else": true, "for": true, "to": true, "by": true, "while": true, "switch": true,
		"var": true, "varip": true, "and": true, "or": true, "not": true, "break": true, "continue": true, "import": true,
		"export": true, "method": true, "type": true, "in": true}
	pineTypes = map[string]bool{"int": true, "float": true, "bool": true, "color": true, "string": true, "series": true,
		"simple": true, "const": true, "line": true, "label": true, "box": true, "linefill": true, "polyline": true, "table": true}
	pineConsts = map[string]bool{"true": true, "false": true, "na": true}
)

var pineLanguage = &editor.Language{
	Name: "Pine Script", Extensions: []string{".pine"}, LineComment: "//", TabSize: 4, WordChars: ".",
	Brackets:       []editor.BracketPair{{Open: "(", Close: ")"}, {Open: "[", Close: "]"}},
	AutoClose:      []editor.BracketPair{{Open: "(", Close: ")"}, {Open: "[", Close: "]"}, {Open: `"`, Close: `"`, NotIn: []editor.TokenKind{editor.TokenString}}},
	IncreaseIndent: regexp.MustCompile(`(=>\s*(//.*)?$)|(^\s*(if|else|for|while|switch)\b)`),
	Tokenizer:      editor.TokenizerFunc(tokenizePine),
}

func tokenizePine(line string, state uint64, toks []editor.Token) ([]editor.Token, uint64) {
	add := func(end int, kind editor.TokenKind) { toks = append(toks, editor.Token{End: end, Kind: kind}) }
	i := 0
	for i < len(line) {
		c := line[i]
		switch {
		case strings.HasPrefix(line[i:], "//"):
			add(len(line), editor.TokenComment)
			return toks, 0
		case c == '"' || c == '\'':
			j := i + 1
			for j < len(line) && line[j] != c {
				if line[j] == '\\' {
					j++
				}
				j++
			}
			i = min(j+1, len(line))
			add(i, editor.TokenString)
		case c == '#':
			j := i + 1
			for j < len(line) && isHexDigit(line[j]) {
				j++
			}
			i = j
			add(i, editor.TokenConstant)
		case c >= '0' && c <= '9':
			j := i
			for j < len(line) && (line[j] >= '0' && line[j] <= '9' || line[j] == '.' || line[j] == 'e' || line[j] == 'E') {
				j++
			}
			i = j
			add(i, editor.TokenNumber)
		case c == '_' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z':
			j := i
			for j < len(line) && (line[j] == '_' || line[j] == '.' || line[j] >= 'a' && line[j] <= 'z' || line[j] >= 'A' && line[j] <= 'Z' || line[j] >= '0' && line[j] <= '9') {
				j++
			}
			w := line[i:j]
			k := 0
			for k = j; k < len(line) && line[k] == ' '; k++ {
			}
			kind := editor.TokenVariable
			switch {
			case pineKeywords[w]:
				kind = editor.TokenKeyword
			case pineTypes[w] && (k >= len(line) || line[k] != '('):
				kind = editor.TokenType
			case pineConsts[w]:
				kind = editor.TokenConstant
			case k < len(line) && line[k] == '(':
				kind = editor.TokenFunction
			case strings.Contains(w, "."):
				kind = editor.TokenProperty
			}
			i = j
			add(i, kind)
		case strings.ContainsRune("+-*/%=<>!?:", rune(c)):
			i++
			add(i, editor.TokenOperator)
		case c == ' ' || c == '\t':
			j := i
			for j < len(line) && (line[j] == ' ' || line[j] == '\t') {
				j++
			}
			i = j
			add(i, editor.TokenText)
		default:
			i++
			add(i, editor.TokenPunctuation)
		}
	}
	return toks, 0
}

func isHexDigit(c byte) bool {
	return c >= '0' && c <= '9' || c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F'
}
