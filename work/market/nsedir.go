package market

import (
	"bytes"
	"context"
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
)

// The search finds India's shares on the computer as it finds the US ones:
// the NSE lists every share it trades, about 2,600, in a file of 190 KB
// published every day. OpenBar keeps it a week, as Nasdaq's.
const nseListURL = "https://nsearchives.nseindia.com/content/equities/EQUITY_L.csv"

// NSEList downloads the NSE's list, for ParseNSEList.
func NSEList(ctx context.Context, c *http.Client) ([]byte, error) {
	body, err := get(ctx, c, nseListURL)
	if err != nil {
		return nil, fmt.Errorf("nse list: %w", err)
	}
	if _, err := ParseNSEList(body); err != nil {
		return nil, fmt.Errorf("nse list: %w", err)
	}
	return body, nil
}

// ParseNSEList reads the NSE's list into markets as OpenBar names them
// (NSE:RELIANCE), with the companies' names.
func ParseNSEList(data []byte) ([]Instrument, error) {
	if !bytes.HasPrefix(data, []byte("SYMBOL,NAME OF COMPANY,")) {
		return nil, errors.New("not the NSE's list of shares")
	}
	r := csv.NewReader(bytes.NewReader(data))
	r.FieldsPerRecord, r.LazyQuotes, r.ReuseRecord = -1, true, true
	r.Read() // the heading
	seen := map[string]bool{}
	var out []Instrument
	for {
		f, err := r.Read()
		if err == io.EOF {
			break
		}
		if err != nil || len(f) < 2 {
			continue
		}
		code := strings.TrimSpace(f[0])
		if !inCode(code) || seen[code] {
			continue
		}
		seen[code] = true
		in := inStock(code)
		in.Name = strings.TrimSpace(f[1])
		out = append(out, in)
	}
	if len(out) < 1000 {
		return nil, fmt.Errorf("only %d shares", len(out))
	}
	return out, nil
}
