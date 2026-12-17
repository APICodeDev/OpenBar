package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"image/png"
	"io"
	"net"
	"net/http"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	mygostyle "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"candle/lang"
	"candle/market"
)

func TestFormatBarsCSV(t *testing.T) {
	t.Run("empty bars outputs header only", func(t *testing.T) {
		got := string(formatBarsCSV(nil, nil))
		want := "time,timestamp_ms,open,high,low,close,volume\n"
		if got != want {
			t.Fatalf("got %q, want %q", got, want)
		}
	})

	t.Run("UTC and timezone formatting", func(t *testing.T) {
		ts1 := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC).UnixMilli()
		ts2 := time.Date(2026, 6, 1, 13, 0, 0, 0, time.UTC).UnixMilli()
		bars := []market.Bar{
			{T: ts1, O: 80000.5, H: 80500.25, L: 79900, C: 80250.75, V: 1234.5678},
			{T: ts2, O: 80250.75, H: 80800, L: 80100.1, C: 80750, V: 900},
		}

		utcCSV := string(formatBarsCSV(bars, nil))
		wantUTC := strings.Join([]string{
			"time,timestamp_ms,open,high,low,close,volume",
			"2026-06-01T12:00:00Z," + strconv.FormatInt(ts1, 10) + ",80000.5,80500.25,79900,80250.75,1234.5678",
			"2026-06-01T13:00:00Z," + strconv.FormatInt(ts2, 10) + ",80250.75,80800,80100.1,80750,900",
			"",
		}, "\n")
		if utcCSV != wantUTC {
			t.Fatalf("UTC CSV mismatch:\ngot:\n%s\nwant:\n%s", utcCSV, wantUTC)
		}

		sh, err := time.LoadLocation("Asia/Shanghai")
		if err != nil {
			t.Fatal(err)
		}
		shCSV := string(formatBarsCSV(bars[:1], sh))
		wantSH := "time,timestamp_ms,open,high,low,close,volume\n" +
			"2026-06-01T20:00:00+08:00," + strconv.FormatInt(ts1, 10) + ",80000.5,80500.25,79900,80250.75,1234.5678\n"
		if shCSV != wantSH {
			t.Fatalf("Shanghai CSV mismatch:\ngot:\n%s\nwant:\n%s", shCSV, wantSH)
		}
	})
}

func TestLocalAPIEndToEnd(t *testing.T) {
	a := testApp()
	a.file = filepath.Join(t.TempDir(), "settings.json")
	a.addIndicator(&indKinds[0])
	a.compares = []*compareSeries{{Symbol: "ETHUSDT", Color: hexColor(mygostyle.Hex("#ff9800"))}}

	// Render frames first so bounds and palette are populated for snapshot.png.
	tt := newTester(a, true)

	// Strictly enforce 127.0.0.1 loopback binding.
	if err := a.startLocalAPIOn("0.0.0.0:0"); err == nil {
		a.stopLocalAPI()
		t.Fatal("startLocalAPIOn(0.0.0.0:0) should fail")
	}

	// Wire a dedicated main-thread goroutine so every HTTP request exercises
	// asynchronous a.post marshaling under -race.
	mainCh := make(chan func(), 64)
	mainDone := make(chan struct{})
	go func() {
		defer close(mainDone)
		for fn := range mainCh {
			fn()
		}
	}()
	a.post = func(fn func()) { mainCh <- fn }
	onMain := func(fn func()) {
		done := make(chan struct{})
		mainCh <- func() {
			defer close(done)
			fn()
		}
		<-done
	}
	shutdownOnce := sync.OnceFunc(func() {
		onMain(a.shutdown)
		close(mainCh)
		<-mainDone
	})
	t.Cleanup(shutdownOnce)

	var baseURL string
	onMain(func() {
		if err := a.startLocalAPIOn("127.0.0.1:0"); err != nil {
			t.Fatalf("startLocalAPIOn failed: %v", err)
		}
		if !strings.HasPrefix(a.apiAddr, "127.0.0.1:") {
			t.Fatalf("expected 127.0.0.1 address, got %q", a.apiAddr)
		}
		baseURL = "http://" + a.apiAddr
	})

	client := &http.Client{Timeout: 5 * time.Second}
	doReq := func(method, path, body string) *http.Response {
		t.Helper()
		var r io.Reader
		if body != "" {
			r = strings.NewReader(body)
		}
		req, err := http.NewRequest(method, baseURL+path, r)
		if err != nil {
			t.Fatal(err)
		}
		if body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		resp, err := client.Do(req)
		if err != nil {
			t.Fatalf("%s %s failed: %v", method, path, err)
		}
		return resp
	}

	// 1. GET /api/state
	resp := doReq(http.MethodGet, "/api/state", "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/state status=%d", resp.StatusCode)
	}
	var st struct {
		Symbol        string   `json:"symbol"`
		Interval      string   `json:"interval"`
		ChartType     string   `json:"chartType"`
		Scale         string   `json:"scale"`
		LastPrice     float64  `json:"lastPrice"`
		BarCount      int      `json:"barCount"`
		ReplayActive  bool     `json:"replayActive"`
		Watchlist     []string `json:"watchlist"`
		Indicators    []string `json:"indicators"`
		Compares      []string `json:"compares"`
		AlertsCount   int      `json:"alertsCount"`
		DrawingsCount int      `json:"drawingsCount"`
		NotesCount    int      `json:"notesCount"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&st); err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if st.Symbol != "BTCUSDT" || st.Interval != "1h" || st.BarCount != 600 || st.LastPrice <= 0 || st.ReplayActive {
		t.Fatalf("unexpected /api/state: %+v", st)
	}
	if len(st.Watchlist) == 0 || len(st.Indicators) != 1 || len(st.Compares) != 1 || st.Compares[0] != "ETHUSDT" {
		t.Fatalf("unexpected /api/state lists: %+v", st)
	}

	// 2. GET /api/bars?limit=10
	resp = doReq(http.MethodGet, "/api/bars?limit=10", "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/bars status=%d", resp.StatusCode)
	}
	var barsResp struct {
		Symbol   string `json:"symbol"`
		Interval string `json:"interval"`
		Count    int    `json:"count"`
		Bars     []struct {
			T int64   `json:"t"`
			O float64 `json:"o"`
			H float64 `json:"h"`
			L float64 `json:"l"`
			C float64 `json:"c"`
			V float64 `json:"v"`
		} `json:"bars"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&barsResp); err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if barsResp.Symbol != "BTCUSDT" || barsResp.Interval != "1h" || barsResp.Count != 10 || len(barsResp.Bars) != 10 {
		t.Fatalf("unexpected /api/bars: count=%d len=%d", barsResp.Count, len(barsResp.Bars))
	}
	for i := 1; i < len(barsResp.Bars); i++ {
		if barsResp.Bars[i].T <= barsResp.Bars[i-1].T {
			t.Fatalf("bars not chronological at %d: %d <= %d", i, barsResp.Bars[i].T, barsResp.Bars[i-1].T)
		}
	}

	// 3. GET /api/export.csv
	resp = doReq(http.MethodGet, "/api/export.csv", "")
	csvBytes, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || !strings.HasPrefix(resp.Header.Get("Content-Type"), "text/csv") {
		t.Fatalf("GET /api/export.csv status=%d ct=%q", resp.StatusCode, resp.Header.Get("Content-Type"))
	}
	lines := strings.Split(strings.TrimSpace(string(csvBytes)), "\n")
	if len(lines) != 601 || lines[0] != "time,timestamp_ms,open,high,low,close,volume" {
		t.Fatalf("unexpected CSV: %d lines, header=%q", len(lines), lines[0])
	}

	// 4. GET /api/snapshot.png
	resp = doReq(http.MethodGet, "/api/snapshot.png", "")
	pngBytes, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || resp.Header.Get("Content-Type") != "image/png" {
		t.Fatalf("GET /api/snapshot.png status=%d ct=%q", resp.StatusCode, resp.Header.Get("Content-Type"))
	}
	img, err := png.Decode(bytes.NewReader(pngBytes))
	if err != nil || img.Bounds().Dx() == 0 || img.Bounds().Dy() == 0 {
		t.Fatalf("snapshot PNG invalid: bounds=%v err=%v", img, err)
	}

	// 5. POST /api/alert
	resp = doReq(http.MethodPost, "/api/alert", `{"price":85000,"cond":"up","note":"Breakout level"}`)
	var alertRes struct {
		OK     bool    `json:"ok"`
		ID     int64   `json:"id"`
		Symbol string  `json:"symbol"`
		Price  float64 `json:"price"`
		Cond   string  `json:"cond"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&alertRes); err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || !alertRes.OK || alertRes.ID <= 0 || alertRes.Symbol != "BTCUSDT" || alertRes.Price != 85000 || alertRes.Cond != "up" {
		t.Fatalf("unexpected POST /api/alert: status=%d res=%+v", resp.StatusCode, alertRes)
	}
	saved := loadSettings(a.file)
	if len(saved.Alerts) != 1 || saved.Alerts[0].Price != 85000 || !saved.Alerts[0].Once {
		t.Fatalf("alert not persisted: %+v", saved.Alerts)
	}

	// 6. POST /api/drawing (hline, text, trend)
	resp = doReq(http.MethodPost, "/api/drawing", `{"kind":"hline","price":82500,"color":"#ff9800","text":"Key resistance"}`)
	var drawRes struct {
		OK   bool   `json:"ok"`
		ID   int64  `json:"id"`
		Kind string `json:"kind"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&drawRes); err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || !drawRes.OK || drawRes.ID <= 0 || drawRes.Kind != "hline" {
		t.Fatalf("unexpected POST /api/drawing hline: status=%d res=%+v", resp.StatusCode, drawRes)
	}
	resp = doReq(http.MethodPost, "/api/drawing", `{"kind":"trend","price":79000,"price2":83000}`)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("POST /api/drawing trend status=%d", resp.StatusCode)
	}
	resp = doReq(http.MethodPost, "/api/drawing", `{"kind":"text","price":81000,"text":"Support zone"}`)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("POST /api/drawing text status=%d", resp.StatusCode)
	}
	saved = loadSettings(a.file)
	if len(saved.Drawings["BTCUSDT"]) != 3 || saved.Drawings["BTCUSDT"][0].Kind != "hline" || saved.Drawings["BTCUSDT"][0].Pts[0].P != 82500 {
		t.Fatalf("drawings not persisted: %+v", saved.Drawings["BTCUSDT"])
	}

	// 7. POST /api/notes + GET /api/notes + parallel race check
	resp = doReq(http.MethodPost, "/api/notes", `{"text":"AI detected bullish engulfing near 80k"}`)
	var noteRes struct {
		OK   bool    `json:"ok"`
		Note apiNote `json:"note"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&noteRes); err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || !noteRes.OK || noteRes.Note.Author != "agent" || noteRes.Note.Interval != "1h" || noteRes.Note.Price <= 0 {
		t.Fatalf("unexpected POST /api/notes: status=%d res=%+v", resp.StatusCode, noteRes)
	}

	resp = doReq(http.MethodGet, "/api/notes", "")
	var notesList struct {
		Symbol string    `json:"symbol"`
		Notes  []apiNote `json:"notes"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&notesList); err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || notesList.Symbol != "BTCUSDT" || len(notesList.Notes) != 1 || notesList.Notes[0].Author != "agent" {
		t.Fatalf("unexpected GET /api/notes: status=%d res=%+v", resp.StatusCode, notesList)
	}

	// Concurrent reads to exercise -race under parallel HTTP traffic.
	var wg sync.WaitGroup
	for range 6 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			r1 := doReq(http.MethodGet, "/api/state", "")
			_, _ = io.Copy(io.Discard, r1.Body)
			r1.Body.Close()
			r2 := doReq(http.MethodGet, "/api/notes?symbol=*", "")
			_, _ = io.Copy(io.Discard, r2.Body)
			r2.Body.Close()
		}()
	}
	wg.Wait()

	// 8. Error handling (4xx JSON errors)
	for _, tc := range []struct {
		method, path, body string
		wantStatus         int
	}{
		{http.MethodPost, "/api/state", "", http.StatusMethodNotAllowed},
		{http.MethodGet, "/api/chart", "", http.StatusMethodNotAllowed},
		{http.MethodDelete, "/api/notes", "", http.StatusMethodNotAllowed},
		{http.MethodGet, "/api/bars?limit=abc", "", http.StatusBadRequest},
		{http.MethodPost, "/api/chart", `{bad`, http.StatusBadRequest},
		{http.MethodPost, "/api/chart", `{"interval":"999x"}`, http.StatusBadRequest},
		{http.MethodPost, "/api/alert", `{"price":-10}`, http.StatusBadRequest},
		{http.MethodPost, "/api/alert", `{"price":100,"cond":"bogus"}`, http.StatusBadRequest},
		{http.MethodPost, "/api/drawing", `{"kind":"circle","price":100}`, http.StatusBadRequest},
		{http.MethodPost, "/api/drawing", `{"kind":"trend","price":100}`, http.StatusBadRequest},
		{http.MethodPost, "/api/notes", `{"text":"   "}`, http.StatusBadRequest},
	} {
		r := doReq(tc.method, tc.path, tc.body)
		var errObj map[string]string
		_ = json.NewDecoder(r.Body).Decode(&errObj)
		r.Body.Close()
		if r.StatusCode != tc.wantStatus || errObj["error"] == "" {
			t.Errorf("%s %s: status=%d want=%d body=%v", tc.method, tc.path, r.StatusCode, tc.wantStatus, errObj)
		}
	}

	// 8b. Browser CSRF / DNS-rebinding protections: reject Origin, non-loopback Host, and non-JSON POST.
	{
		req, _ := http.NewRequest(http.MethodPost, baseURL+"/api/notes", strings.NewReader(`{"text":"csrf"}`))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Origin", "https://evil.example")
		r, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		r.Body.Close()
		if r.StatusCode != http.StatusForbidden {
			t.Fatalf("Origin header: status=%d want 403", r.StatusCode)
		}
	}
	{
		req, _ := http.NewRequest(http.MethodGet, baseURL+"/api/state", nil)
		req.Host = "evil.example:19836"
		r, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		r.Body.Close()
		if r.StatusCode != http.StatusForbidden {
			t.Fatalf("non-loopback Host: status=%d want 403", r.StatusCode)
		}
	}
	{
		req, _ := http.NewRequest(http.MethodPost, baseURL+"/api/notes", strings.NewReader(`{"text":"plain"}`))
		req.Header.Set("Content-Type", "text/plain")
		r, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		r.Body.Close()
		if r.StatusCode != http.StatusUnsupportedMediaType {
			t.Fatalf("text/plain POST: status=%d want 415", r.StatusCode)
		}
	}

	// 9. POST /api/chart switches symbol & interval cleanly.
	resp = doReq(http.MethodPost, "/api/chart", `{"symbol":"ETHUSDT","interval":"4h"}`)
	var chartRes struct {
		OK       bool   `json:"ok"`
		Symbol   string `json:"symbol"`
		Interval string `json:"interval"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&chartRes); err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || !chartRes.OK || chartRes.Symbol != "ETHUSDT" || chartRes.Interval != "4h" {
		t.Fatalf("unexpected POST /api/chart: status=%d res=%+v", resp.StatusCode, chartRes)
	}
	// A perpetual has no bars of seconds: the answer says the minutes shown.
	resp = doReq(http.MethodPost, "/api/chart", `{"symbol":"ETHUSDT.P","interval":"15s"}`)
	if err := json.NewDecoder(resp.Body).Decode(&chartRes); err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if chartRes.Symbol != "ETHUSDT.P" || chartRes.Interval != "1m" {
		t.Fatalf("15s asked on a perpetual: %+v, want 1m", chartRes)
	}

	// Snapshot returns 503 when chart bars are empty right after symbol switch.
	resp = doReq(http.MethodGet, "/api/snapshot.png", "")
	resp.Body.Close()
	if resp.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("empty chart snapshot status=%d, want 503", resp.StatusCode)
	}

	// 10. Shutdown cleanly closes listener, then verify the agent note renders with AI badge.
	shutdownOnce()

	if a.api != nil || a.apiAddr != "" {
		t.Fatalf("shutdown left API active: api=%v addr=%q", a.api != nil, a.apiAddr)
	}
	if _, err := client.Get(baseURL + "/api/state"); err == nil {
		t.Fatal("expected HTTP request to fail after shutdown")
	}

	// Switch back to BTCUSDT on tester and verify the agent note renders in Chart Notes modal with AI badge.
	a.post = func(fn func()) { fn() }
	a.open("BTCUSDT", "1h")
	a.bars, a.loading, a.stream = fakeBars(200, 3_600_000), false, live
	a.openNotes()
	tt.Frame()
	tt.Frame()
	for _, want := range []string{"交易笔记", "AI", "AI detected bullish engulfing near 80k"} {
		if !tt.HasText(want) {
			t.Errorf("Notes modal missing %q after agent POST: %v", want, tt.Texts())
		}
	}
}

func freeLoopbackPort(t *testing.T) int {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()
	return port
}

func TestNotesCSVAndSettingsUI(t *testing.T) {
	a := testApp()
	a.set.DrawTools = false
	a.file = filepath.Join(t.TempDir(), "settings.json")
	var savedCSVName string
	var savedCSVBytes []byte
	var csvErr error
	a.saveCSV = func(name string, data []byte) (string, error) {
		savedCSVName, savedCSVBytes = name, data
		if csvErr != nil {
			return "", csvErr
		}
		return "/tmp/" + name, nil
	}
	tt := newTester(a, true)
	t.Cleanup(a.shutdown)

	// 1. Open Chart Notes via top-bar "工具" -> "交易笔记".
	click(t, tt, "工具")
	for _, want := range []string{"交易笔记", "Alt+N", "导出 CSV 数据…", "本地 AI / API"} {
		if !tt.HasText(want) {
			t.Errorf("Tools popover missing %q in %v", want, tt.Texts())
		}
	}
	click(t, tt, "交易笔记")
	if !a.notesOpen || !a.modalOpen() {
		t.Fatalf("Tools -> 交易笔记 did not open modal: open=%v modal=%v", a.notesOpen, a.modalOpen())
	}
	if !tt.HasText("还没有交易笔记") {
		t.Fatalf("empty state missing in %v", tt.Texts())
	}

	// 2. Add user note via UI button + agent note + another symbol's note.
	a.notesInput = "突破 80,000 后回踩确认，计划轻仓试多"
	tt.Frame()
	click(t, tt, "添加笔记")
	if a.notesInput != "" || len(a.set.Notes["BTCUSDT"]) != 1 {
		t.Fatalf("adding user note failed: input=%q notes=%+v", a.notesInput, a.set.Notes["BTCUSDT"])
	}
	// Inject an AI/agent note on BTCUSDT and a user note on ETHUSDT.
	time.Sleep(2 * time.Millisecond)
	a.addNote("BTCUSDT", "RSI(14) 处于强势区间且放量突破前高，注意 82,500 阻力位", "agent")
	a.addNote("ETHUSDT", "ETH 联动走强，观察 1h 均线支撑", "")
	tt.Frame()
	tt.Frame()

	for _, want := range []string{
		"交易笔记", "当前品种", "全部品种", "AI",
		"突破 80,000 后回踩确认，计划轻仓试多",
		"RSI(14) 处于强势区间且放量突破前高，注意 82,500 阻力位",
	} {
		if !tt.HasText(want) {
			t.Errorf("Notes modal missing %q in %v", want, tt.Texts())
		}
	}
	if tt.HasText("ETH 联动走强，观察 1h 均线支撑") {
		t.Error("current-symbol filter should hide ETHUSDT note")
	}

	// Capture dark Chinese screenshot of Chart Notes modal.
	tt.MoveTo(testPoint(1319, 819))
	tt.Frame()
	tt.Frame()
	shot(t, tt, "notes-dark")

	// 3. Toggle "全部品种", verify ETH note shows, toggle back, delete a note, verify settings.json persistence.
	click(t, tt, "全部品种")
	if !a.set.NotesAll || !tt.HasText("ETH 联动走强，观察 1h 均线支撑") {
		t.Fatalf("全部品种 did not show ETH note: notesAll=%v texts=%v", a.set.NotesAll, tt.Texts())
	}
	click(t, tt, "当前品种")
	if a.set.NotesAll {
		t.Fatal("clicking 当前品种 did not switch filter back")
	}
	click(t, tt, "删除笔记")
	if len(a.set.Notes["BTCUSDT"]) != 1 {
		t.Fatalf("expected 1 BTC note after delete, got %d", len(a.set.Notes["BTCUSDT"]))
	}
	persisted := loadSettings(a.file)
	if len(persisted.Notes["BTCUSDT"]) != 1 || len(persisted.Notes["ETHUSDT"]) != 1 {
		t.Fatalf("notes not persisted to settings.json: %+v", persisted.Notes)
	}

	// 4. Close via "关闭笔记", reopen via Alt+N.
	click(t, tt, "关闭笔记")
	if a.notesOpen || a.modalOpen() {
		t.Fatal("关闭笔记 did not close Notes modal")
	}
	press(tt, ui.Alt, ui.KeyN)
	if !a.notesOpen || !a.modalOpen() {
		t.Fatal("Alt+N did not reopen Notes modal")
	}
	click(t, tt, "关闭笔记")

	// 5. Verify chart context menu has "导出 CSV 数据…".
	tt.RightClickAt(testPoint(a.bounds.X+200, 300))
	if menu := tt.Menu(); !slices.Contains(menu, "导出 CSV 数据…") {
		t.Errorf("chart context menu missing 导出 CSV 数据…: %v", menu)
	}
	tt.CloseMenu()

	// 6. Export CSV via Snapshot popover and Tools popover.
	wantCSV := formatBarsCSV(a.bars, a.set.Chart.loc())
	click(t, tt, "图表截图")
	click(t, tt, "导出 CSV 数据…")
	if !strings.HasPrefix(savedCSVName, "BTCUSDT-1h-") || !strings.HasSuffix(savedCSVName, ".csv") || !bytes.Equal(savedCSVBytes, wantCSV) {
		t.Fatalf("snapshot popover CSV export mismatch: name=%q len=%d want=%d", savedCSVName, len(savedCSVBytes), len(wantCSV))
	}
	if !noticeHas(a, "已导出 CSV：/tmp/"+savedCSVName) {
		t.Fatalf("expected CSV exported toast, notices=%v", a.notices)
	}

	savedCSVName, savedCSVBytes = "", nil
	click(t, tt, "工具")
	click(t, tt, "导出 CSV 数据…")
	if !bytes.Equal(savedCSVBytes, wantCSV) {
		t.Fatalf("tools popover CSV export mismatch: len=%d want=%d", len(savedCSVBytes), len(wantCSV))
	}

	// Error and empty-bars notices.
	csvErr = errors.New("disk full")
	a.exportCSV()
	if !noticeHas(a, "CSV 没导出上：disk full") {
		t.Fatalf("expected CSV error notice, notices=%v", a.notices)
	}
	csvErr = nil
	origBars := a.bars
	a.bars = nil
	a.exportCSV()
	if !noticeHas(a, "没有可导出的 K 线数据") {
		t.Fatalf("expected empty bars notice, notices=%v", a.notices)
	}
	a.bars = origBars

	// 7. Settings › Data source: enable/cancel/disable Local API.
	port := freeLoopbackPort(t)
	click(t, tt, "工具")
	click(t, tt, "本地 AI / API")
	if !a.dialog || settingsPages[a.page].label != "本地接口" {
		t.Fatalf("本地 AI / API did not open Settings › Local API: dialog=%v page=%q", a.dialog, settingsPages[a.page].label)
	}
	if !tt.HasText("本地 AI / Agent 接口") || !tt.HasText("未启用") {
		t.Fatalf("Local API page missing Local API section: %v", tt.Texts())
	}
	a.apiPortInput = strconv.Itoa(port)
	click(t, tt, "启用本地 HTTP API（仅限 127.0.0.1）")
	click(t, tt, "确认")
	if a.api == nil || a.apiAddr != "127.0.0.1:"+strconv.Itoa(port) {
		t.Fatalf("Local API did not start on confirm: api=%v addr=%q err=%q", a.api != nil, a.apiAddr, a.apiErr)
	}
	if s := loadSettings(a.file); !s.LocalAPI || s.LocalAPIPort != port {
		t.Fatalf("Local API settings not persisted: %+v", s)
	}

	// Reopen Settings › Data source: verify running status, test Cancel restores state.
	click(t, tt, "工具")
	click(t, tt, "本地 AI / API")
	if !tt.HasText("运行中：http://127.0.0.1:" + strconv.Itoa(port)) {
		t.Fatalf("running status missing: %v", tt.Texts())
	}
	click(t, tt, "启用本地 HTTP API（仅限 127.0.0.1）")
	click(t, tt, "取消")
	if !a.set.LocalAPI || a.api == nil {
		t.Fatalf("Cancel should keep Local API enabled and running: set=%v api=%v", a.set.LocalAPI, a.api != nil)
	}

	// Disable and confirm.
	click(t, tt, "工具")
	click(t, tt, "本地 AI / API")
	click(t, tt, "启用本地 HTTP API（仅限 127.0.0.1）")
	click(t, tt, "确认")
	if a.set.LocalAPI || a.api != nil {
		t.Fatalf("Confirm disabling did not stop Local API: set=%v api=%v", a.set.LocalAPI, a.api != nil)
	}

	// 8. English light mode: verify zero Han leakage across Tools popover, Chart Notes, and Settings › Data source.
	lang.Set("en")
	t.Cleanup(func() { lang.Set("") })
	aEn := testApp()
	aEn.set.DrawTools = false
	aEn.addNote("BTCUSDT", "Watching 80k breakout retest for long entry", "")
	aEn.addNote("BTCUSDT", "AI flagged rising volume with EMA20 support", "agent")
	enPort := freeLoopbackPort(t)
	aEn.set.LocalAPI = true
	aEn.set.LocalAPIPort = enPort
	aEn.syncLocalAPI()
	t.Cleanup(aEn.shutdown)

	ttEn := newTester(aEn, false)
	noChinese := func(where string) {
		t.Helper()
		ttEn.Frame()
		ttEn.Frame()
		for _, txt := range ttEn.Texts() {
			if han(txt) {
				t.Errorf("English %s showed Chinese: %q", where, txt)
			}
		}
	}

	click(t, ttEn, "Tools")
	noChinese("Tools popover")
	for _, want := range []string{"Chart notes", "Export CSV data…", "Local AI / API"} {
		if !ttEn.HasText(want) {
			t.Errorf("English Tools popover missing %q in %v", want, ttEn.Texts())
		}
	}
	click(t, ttEn, "Chart notes")
	noChinese("Chart notes modal")
	for _, want := range []string{"Chart notes", "This symbol", "All symbols", "Add note", "AI"} {
		if !ttEn.HasText(want) {
			t.Errorf("English Chart notes missing %q in %v", want, ttEn.Texts())
		}
	}
	click(t, ttEn, "Close notes")

	click(t, ttEn, "Tools")
	click(t, ttEn, "Local AI / API")
	noChinese("Settings › Local API")
	for _, want := range []string{
		"Data source", "Local AI / Agent API",
		"Enable local HTTP API (127.0.0.1 only)",
		"API port", "Running: http://127.0.0.1:" + strconv.Itoa(enPort), "Endpoints",
	} {
		if !ttEn.HasText(want) {
			t.Errorf("English Settings › Local API missing %q in %v", want, ttEn.Texts())
		}
	}
	ttEn.MoveTo(testPoint(1319, 819))
	ttEn.Frame()
	ttEn.Frame()
	shot(t, ttEn, "settings-data-light-en")

	// Invalid API port shows inline validation error in English and preserves previous port on OK.
	field, found := ttEn.AccessByRole(ui.RoleTextField, "API port")
	if !found {
		t.Fatal("missing API port text field")
	}
	ttEn.ClickAt(field.Bounds.Center())
	ttEn.Key(ui.Cmd, ui.KeyA)
	ttEn.Type("80")
	ttEn.Frame()
	noChinese("Settings › Local API (invalid port)")
	if !ttEn.HasText("Port must be 1024–65535 (blank uses 19836)") {
		t.Fatalf("missing inline port validation error in %v", ttEn.Texts())
	}
	click(t, ttEn, "OK")
	if aEn.set.LocalAPIPort != enPort {
		t.Fatalf("invalid port overwrote LocalAPIPort: got %d want %d", aEn.set.LocalAPIPort, enPort)
	}
	if len(aEn.notices) == 0 || !strings.Contains(aEn.notices[len(aEn.notices)-1].text, "Invalid API port") {
		t.Fatalf("expected invalid-port toast notice, got %+v", aEn.notices)
	}
}
