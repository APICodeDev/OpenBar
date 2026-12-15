package market

import (
	"fmt"
	"slices"
	"strings"
	"testing"
)

// nseList is the NSE's list of n made-up shares and a few as the NSE writes
// them: a name with a comma in quotes, codes with & and -, one twice.
func nseList(n int) []byte {
	var b strings.Builder
	b.WriteString("SYMBOL,NAME OF COMPANY, SERIES, DATE OF LISTING, PAID UP VALUE, MARKET LOT, ISIN NUMBER, FACE VALUE\n")
	for i := range n {
		fmt.Fprintf(&b, "Z%c%c%c,Made Up %d Limited,EQ,06-OCT-2008,5,1,INE144J01027,5\n", 'A'+i/676%26, 'A'+i/26%26, 'A'+i%26, i)
	}
	b.WriteString("RELIANCE,Reliance Industries Limited,EQ,29-NOV-1995,10,1,INE002A01018,10\n")
	b.WriteString("M&M,Mahindra & Mahindra Limited,EQ,08-NOV-1995,5,1,INE101A01026,5\n")
	b.WriteString("BAJAJ-AUTO,\"Bajaj Auto Limited, Pune\",EQ,26-MAY-2008,10,1,INE917I01010,10\n")
	b.WriteString("RELIANCE,Reliance Industries Limited,BE,29-NOV-1995,10,1,INE002A01018,10\n")
	b.WriteString("bad code,Not A Share,EQ,01-JAN-2000,1,1,X,1\n")
	return []byte(b.String())
}

func TestParseNSEList(t *testing.T) {
	list, err := ParseNSEList(nseList(1200))
	if err != nil || len(list) != 1203 {
		t.Fatalf("%d shares, %v", len(list), err)
	}
	for _, want := range []Instrument{
		{ID: "NSE:RELIANCE", Ticker: "RELIANCE.NS", Name: "Reliance Industries Limited"},
		{ID: "NSE:M&M", Ticker: "M&M.NS", Name: "Mahindra & Mahindra Limited"},
		{ID: "NSE:BAJAJ-AUTO", Ticker: "BAJAJ-AUTO.NS", Name: "Bajaj Auto Limited, Pune"},
	} {
		i := slices.IndexFunc(list, func(in Instrument) bool { return in.ID == want.ID })
		if i < 0 || list[i].Ticker != want.Ticker || list[i].Name != want.Name || list[i].Loc != kolkata || list[i].Tick != 0.01 {
			t.Errorf("%s: %+v", want.ID, list[max(i, 0)])
		}
	}
	if _, err := ParseNSEList(nseList(10)); err == nil {
		t.Error("a list of 13 taken")
	}
	if _, err := ParseNSEList([]byte("<html>busy</html>")); err == nil {
		t.Error("a page taken for the list")
	}
}
