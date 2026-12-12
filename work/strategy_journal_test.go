package main

import (
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"candle/pine"
	"candle/trading"
)

func TestAutoOrderJournalFailureIsVisible(t *testing.T) {
	a := testApp()
	a.file = filepath.Join(t.TempDir(), "settings.json")
	if err := os.WriteFile(filepath.Join(filepath.Dir(a.file), "trading"), []byte("blocked"), 0o600); err != nil {
		t.Fatal(err)
	}
	a.appendAutoOrder(autoOrderLog{Signal: "entry"})
	if a.autoOrdersErr == "" {
		t.Fatal("journal write failed silently; next automatic entry remains enabled")
	}
	if len(a.autoOrders) != 1 {
		t.Fatal("failed disk write discarded in-memory audit record")
	}
}

func TestAutoOrderJournalFailedReplacementPreservesHistory(t *testing.T) {
	a := testApp()
	a.file = filepath.Join(t.TempDir(), "settings.json")
	a.appendAutoOrder(autoOrderLog{Signal: "first"})
	before, err := os.ReadFile(a.autoOrdersPath())
	if err != nil {
		t.Fatal(err)
	}
	a.appendAutoOrder(autoOrderLog{Signal: "invalid", Price: math.NaN()})
	after, err := os.ReadFile(a.autoOrdersPath())
	if err != nil {
		t.Fatal(err)
	}
	if string(before) != string(after) || a.autoOrdersErr == "" {
		t.Fatal("failed replacement did not preserve the last durable history with an error")
	}
}

func TestAutoJournalErrorBlocksEntriesButAllowsExit(t *testing.T) {
	a, _, f := liveAuto(t)
	run := a.autoState()
	a.autoOrdersLoaded, a.autoOrdersErr = true, "history unavailable"
	a.autoEntry(run, pine.StrategySignal{Kind: "entry", Side: 1, SL: math.NaN(), TP: math.NaN()})
	if len(f.places) != 0 || run.Error != a.autoOrdersErr {
		t.Fatal("journal error allowed new entry")
	}
	run.Dialog = true
	a.autoTab = 1
	tt := newTester(a, true)
	tt.Frame()
	if !tt.HasText("history unavailable") {
		t.Fatalf("journal error not shown in manager: %v", tt.Texts())
	}
	st := a.autoAccountStateFor(run.Cfg.Account)
	st.Positions = []trading.Position{{Symbol: a.realTrade.Symbol, Side: "long", Amount: "0.002"}}
	f.positions = st.Positions
	a.autoExit(run, pine.StrategySignal{Kind: "exit", Side: 1})
	if len(f.closes) != 1 {
		t.Fatal("journal error blocked risk-reducing close")
	}
}

func TestAutoOrderJournalCorruptionStopsEntries(t *testing.T) {
	a := testApp()
	a.file = filepath.Join(t.TempDir(), "settings.json")
	if err := os.MkdirAll(filepath.Dir(a.autoOrdersPath()), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(a.autoOrdersPath(), []byte("[{truncated"), 0o600); err != nil {
		t.Fatal(err)
	}
	a.loadAutoOrders()
	if a.autoOrdersErr == "" {
		t.Fatal("corrupt journal was treated as empty successful history")
	}
	before, _ := os.ReadFile(a.autoOrdersPath())
	a.appendAutoOrder(autoOrderLog{Signal: "close"})
	after, _ := os.ReadFile(a.autoOrdersPath())
	if string(before) != string(after) {
		t.Fatal("corrupt journal overwritten without recovery")
	}
}

func datedAutoOrders(day string, n int) []autoOrderLog {
	rows := make([]autoOrderLog, 0, n)
	for i := 0; i < n; i++ {
		rows = append(rows, autoOrderLog{
			Time: day + "T00:00:00Z", Sig: day + "-sig-" + strconv.Itoa(i), Key: "run",
			Strategy: "MA", Signal: "L", Action: "买入", Symbol: "BTCUSDT",
			Interval: "1h", Amount: 0.001, Price: 100,
		})
	}
	return rows
}

// Once the active journal is full, the oldest complete day moves to a dated
// archive instead of being silently dropped.
func TestAutoOrdersArchiveOldestDay(t *testing.T) {
	a := testApp()
	a.file = filepath.Join(t.TempDir(), "settings.json")
	a.autoOrdersLoaded = true
	a.autoOrders = append(datedAutoOrders("2026-12-09", 5), datedAutoOrders("2026-12-08", 1000)...)
	a.saveAutoOrders()
	if n, err := a.archiveOldAutoOrders(); err != nil || n != 1000 {
		t.Fatalf("archived %d rows, err=%v", n, err)
	}
	if len(a.autoOrders) != 5 {
		t.Fatalf("active journal = %d rows, want 5", len(a.autoOrders))
	}
	if dates := a.autoArchiveDates(); len(dates) != 1 || dates[0] != "2026-12-08" {
		t.Fatalf("archive dates = %v", dates)
	}
	archived, err := a.loadAutoArchive("2026-12-08")
	if err != nil || len(archived) != 1000 {
		t.Fatalf("archive = %d rows, err=%v", len(archived), err)
	}
	a.saveAutoOrders()
	a.autoOrdersLoaded = false
	a.loadAutoOrders()
	if len(a.autoOrders) != 5 {
		t.Fatalf("reloaded journal = %d rows, want 5", len(a.autoOrders))
	}
}

// A single very busy day must keep the most recent rows in the journal.
func TestAutoArchiveSameDayKeepsRecentRows(t *testing.T) {
	a := testApp()
	a.file = filepath.Join(t.TempDir(), "settings.json")
	all := datedAutoOrders("2026-12-08", 1005)
	a.autoOrdersLoaded, a.autoOrders = true, all
	if _, err := a.archiveOldAutoOrders(); err != nil {
		t.Fatal(err)
	}
	if len(a.autoOrders) != 1000 || a.autoOrders[0].Sig != all[0].Sig {
		t.Fatalf("recent rows lost: %d, first=%q", len(a.autoOrders), a.autoOrders[0].Sig)
	}
	archived, err := a.loadAutoArchive("2026-12-08")
	if err != nil || len(archived) != 5 {
		t.Fatalf("archive = %d rows, err=%v", len(archived), err)
	}
}

func TestAutoArchiveMergeIsIdempotent(t *testing.T) {
	a := testApp()
	a.file = filepath.Join(t.TempDir(), "settings.json")
	day := datedAutoOrders("2026-12-08", 3)
	for i := 0; i < 2; i++ {
		if err := a.writeAutoArchive("2026-12-08", day); err != nil {
			t.Fatal(err)
		}
	}
	rows, err := a.loadAutoArchive("2026-12-08")
	if err != nil || len(rows) != 3 {
		t.Fatalf("duplicate archive rows = %d, err=%v", len(rows), err)
	}
	updated := day[0]
	updated.Status = "已更新"
	if err := a.writeAutoArchive("2026-12-08", []autoOrderLog{updated}); err != nil {
		t.Fatal(err)
	}
	rows, _ = a.loadAutoArchive("2026-12-08")
	if len(rows) != 3 || rows[0].Status != "已更新" {
		t.Fatalf("upserted row not merged: %+v", rows)
	}
}

// A failed archive must leave every audit row in the active journal.
func TestAutoArchiveFailureKeepsActiveRows(t *testing.T) {
	a := testApp()
	dir := t.TempDir()
	a.file = filepath.Join(dir, "settings.json")
	tradingDir := filepath.Join(dir, "trading")
	if err := os.MkdirAll(tradingDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(tradingDir, "auto-orders-archive"), []byte("blocked"), 0o600); err != nil {
		t.Fatal(err)
	}
	a.autoOrdersLoaded, a.autoOrders = true, datedAutoOrders("2026-12-08", 1001)
	if n, err := a.archiveOldAutoOrders(); err == nil || n != 0 {
		t.Fatalf("archive succeeded despite blocked directory: n=%d err=%v", n, err)
	}
	if len(a.autoOrders) != 1001 {
		t.Fatalf("failed archive discarded %d rows", 1001-len(a.autoOrders))
	}
}

func TestCorruptArchiveIsNotOverwritten(t *testing.T) {
	a := testApp()
	a.file = filepath.Join(t.TempDir(), "settings.json")
	if err := os.MkdirAll(a.autoArchiveDir(), 0o700); err != nil {
		t.Fatal(err)
	}
	path := a.autoArchivePath("2026-12-08")
	if err := os.WriteFile(path, []byte("[{broken"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := a.loadAutoArchive("2026-12-08"); err == nil {
		t.Fatal("corrupt archive was treated as empty history")
	}
	before, _ := os.ReadFile(path)
	if err := a.writeAutoArchive("2026-12-08", datedAutoOrders("2026-12-08", 1)); err == nil {
		t.Fatal("corrupt archive was overwritten")
	}
	after, _ := os.ReadFile(path)
	if string(before) != string(after) {
		t.Fatal("failed archive write damaged durable history")
	}
}

// The records tab exposes dated archives and switches the table to the
// selected day without touching the active journal used by audit lookups.
func TestAutoOrdersViewShowsDatedArchive(t *testing.T) {
	a := testApp()
	a.file = filepath.Join(t.TempDir(), "settings.json")
	a.autoOrdersLoaded, a.autoOrders = true, datedAutoOrders("2026-12-09", 2)
	a.saveAutoOrders()
	if err := a.writeAutoArchive("2026-12-08", datedAutoOrders("2026-12-08", 2)); err != nil {
		t.Fatal(err)
	}
	a.autoArchiveDate = "2026-12-08"
	a.autoState().Dialog = true
	a.autoTab = 2
	tt := newTester(a, true)
	tt.Frame()
	texts := strings.Join(tt.Texts(), "\n")
	if !strings.Contains(texts, "历史存档") || !strings.Contains(texts, "2026-12-08 存档") {
		t.Fatalf("archive view not shown: %v", tt.Texts())
	}
	if len(a.autoOrders) != 2 || a.autoArchiveDate != "2026-12-08" {
		t.Fatalf("view switched the active journal: %d rows, date=%q", len(a.autoOrders), a.autoArchiveDate)
	}
}

// Switching back to the current journal must repaint the archive title and
// rows: the picker changes the model, but retained mode only rebuilds when a
// signal it reads moves.
func TestAutoArchiveSwitchRepaints(t *testing.T) {
	a := testApp()
	a.file = filepath.Join(t.TempDir(), "settings.json")
	a.autoOrdersLoaded, a.autoOrders = true, datedAutoOrders("2026-12-09", 2)
	a.saveAutoOrders()
	if err := a.writeAutoArchive("2026-12-08", datedAutoOrders("2026-12-08", 2)); err != nil {
		t.Fatal(err)
	}
	a.autoArchiveDate = "2026-12-08"
	a.autoState().Dialog = true
	a.autoTab = 2
	tt := newTester(a, true)
	tt.Frame()
	if !strings.Contains(strings.Join(tt.Texts(), "\n"), "2026-12-08 存档") {
		t.Fatalf("archive view not shown: %v", tt.Texts())
	}

	click(t, tt, "最近记录")
	if a.autoArchiveDate != "" {
		t.Fatalf("archive date = %q, want current journal", a.autoArchiveDate)
	}
	texts := strings.Join(tt.Texts(), "\n")
	if !strings.Contains(texts, "策略自动交易订单记录") || strings.Contains(texts, "2026-12-08 存档") {
		t.Fatalf("records page did not repaint after archive switch: %v", tt.Texts())
	}
}
