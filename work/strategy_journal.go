package main

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

// The active journal keeps only the most recent rows. Older ones move into
// one dated archive per day instead of being dropped when the cap is reached.
const autoOrdersArchiveLimit = 1000
const autoArchiveMaxBytes = 32 * 1024 * 1024

// Write a complete replacement beside the old journal so an interrupted write
// cannot truncate the history that survived the previous order.
func writeAutoJournal(path string, value any) error {
	if path == "" {
		return nil
	}
	b, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return err
	}
	dir := filepath.Dir(path)
	if err = os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	info, err := os.Lstat(dir)
	if err != nil {
		return err
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return errors.New("journal directory is not a regular directory")
	}
	if err = os.Chmod(dir, 0o700); err != nil {
		return err
	}
	if info, err = os.Lstat(path); err == nil && !info.Mode().IsRegular() {
		return errors.New("journal is not a regular file")
	} else if err != nil && !os.IsNotExist(err) {
		return err
	}
	f, err := os.CreateTemp(dir, ".auto-journal-*")
	if err != nil {
		return err
	}
	tmp := f.Name()
	defer os.Remove(tmp)
	err = f.Chmod(0o600)
	if err == nil {
		_, err = f.Write(b)
	}
	if err == nil {
		err = f.Sync()
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err == nil {
		err = os.Rename(tmp, path)
	}
	return err
}

func (a *application) autoArchiveDir() string {
	if a.file == "" {
		return ""
	}
	return filepath.Join(filepath.Dir(a.file), "trading", "auto-orders-archive")
}

// autoArchivePath accepts only a plain date-like token, so a value read from
// the UI or a filename can never escape the archive directory.
func (a *application) autoArchivePath(date string) string {
	dir := a.autoArchiveDir()
	if dir == "" || len(date) == 0 || len(date) > 16 {
		return ""
	}
	for _, r := range date {
		if (r < '0' || r > '9') && r != '-' {
			return ""
		}
	}
	return filepath.Join(dir, "auto-orders-"+date+".json")
}

func autoOrderArchiveDate(t string) string {
	if len(t) >= 10 && t[4] == '-' && t[7] == '-' {
		if _, err := time.Parse("2006-01-02", t[:10]); err == nil {
			return t[:10]
		}
	}
	return "undated"
}

func sortAutoOrderLogs(rows []autoOrderLog) {
	sort.SliceStable(rows, func(i, j int) bool { return rows[i].Time > rows[j].Time })
}

// readAutoArchive treats a damaged archive as an error instead of overwriting
// it: a failed write must never destroy history that was already durable.
func readAutoArchive(path string) ([]autoOrderLog, error) {
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if len(b) > autoArchiveMaxBytes {
		return nil, errors.New("archive too large to read safely")
	}
	var rows []autoOrderLog
	if err := json.Unmarshal(b, &rows); err != nil {
		return nil, err
	}
	return rows, nil
}

// autoArchiveRowID dedupes rows when the same day is archived more than once.
// Upserted signals carry Sig; older rows without one fall back to their fields.
func autoArchiveRowID(o autoOrderLog) string {
	if o.Sig != "" {
		return o.Sig + "|" + o.Key
	}
	return strings.Join([]string{o.Time, o.Strategy, o.Signal, o.Action, o.Symbol, o.Interval,
		o.Account, o.Status, strconv.FormatFloat(o.Amount, 'f', 8, 64),
		strconv.FormatFloat(o.Price, 'f', 8, 64)}, "|")
}

func (a *application) writeAutoArchive(date string, rows []autoOrderLog) error {
	path := a.autoArchivePath(date)
	if path == "" {
		return errors.New("invalid archive date")
	}
	existing, err := readAutoArchive(path)
	if err != nil {
		return err
	}
	merged := make([]autoOrderLog, 0, len(existing)+len(rows))
	index := make(map[string]int, len(existing)+len(rows))
	for _, o := range existing {
		id := autoArchiveRowID(o)
		if at, ok := index[id]; ok {
			merged[at] = o
		} else {
			index[id] = len(merged)
			merged = append(merged, o)
		}
	}
	// Incoming rows win: an upserted signal can arrive after its first
	// placeholder was archived.
	for _, o := range rows {
		id := autoArchiveRowID(o)
		if at, ok := index[id]; ok {
			merged[at] = o
		} else {
			index[id] = len(merged)
			merged = append(merged, o)
		}
	}
	sortAutoOrderLogs(merged)
	return writeAutoJournal(path, merged)
}

// archiveOldAutoOrders moves the oldest complete day into its dated archive.
// A single very busy day archives only the overflow so the active journal
// always keeps the newest rows. Rows leave memory only after the archive is
// durable, so a failed archive never loses an audit record.
func (a *application) archiveOldAutoOrders() (int, error) {
	total := 0
	for len(a.autoOrders) > autoOrdersArchiveLimit {
		oldestDate := autoOrderArchiveDate(a.autoOrders[len(a.autoOrders)-1].Time)
		newestDate := autoOrderArchiveDate(a.autoOrders[0].Time)
		var day, keep []autoOrderLog
		if oldestDate == newestDate {
			day = append(day, a.autoOrders[autoOrdersArchiveLimit:]...)
			keep = append(keep, a.autoOrders[:autoOrdersArchiveLimit]...)
		} else {
			for _, o := range a.autoOrders {
				if autoOrderArchiveDate(o.Time) == oldestDate {
					day = append(day, o)
				} else {
					keep = append(keep, o)
				}
			}
		}
		if len(day) == 0 {
			break
		}
		if err := a.writeAutoArchive(oldestDate, day); err != nil {
			return total, err
		}
		a.autoOrders = keep
		total += len(day)
	}
	return total, nil
}

func (a *application) autoArchiveDates() []string {
	dir := a.autoArchiveDir()
	if dir == "" {
		return nil
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var dates []string
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() || !strings.HasPrefix(name, "auto-orders-") || !strings.HasSuffix(name, ".json") {
			continue
		}
		date := strings.TrimSuffix(strings.TrimPrefix(name, "auto-orders-"), ".json")
		if a.autoArchivePath(date) == "" {
			continue
		}
		dates = append(dates, date)
	}
	sort.Sort(sort.Reverse(sort.StringSlice(dates)))
	return dates
}

func (a *application) loadAutoArchive(date string) ([]autoOrderLog, error) {
	path := a.autoArchivePath(date)
	if path == "" {
		return nil, errors.New("invalid archive date")
	}
	rows, err := readAutoArchive(path)
	if err != nil {
		return nil, err
	}
	sortAutoOrderLogs(rows)
	return rows, nil
}
