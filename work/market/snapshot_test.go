package market

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
)

// A board comes in pages of 100, largest first, until n are in or the board
// ends; its stocks named as the chart opens them, Hong Kong's yuan counters,
// America's ETNs and units and the unlisted left out.
func TestEastmoneySnapshot(t *testing.T) {
	var asked []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		asked = append(asked, q.Get("fs")+" pn="+q.Get("pn"))
		switch q.Get("fs") + q.Get("pn") {
		case boardFilters[BoardUS] + "1":
			fmt.Fprint(w, `{"data":{"total":103,"diff":[
				{"f2":250.1,"f3":-1.18,"f6":5e10,"f8":0.8,"f9":33.2,"f12":"AAPL","f13":105,"f14":"苹果","f20":3.7e12,"f23":50.1,"f25":12.5,"f100":"信息技术"},
				{"f2":480,"f3":0.49,"f6":2e9,"f8":0.2,"f9":"-","f12":"BRK_B","f13":106,"f14":"伯克希尔-B","f20":1e12,"f23":1.6,"f25":3,"f100":"金融"},
				{"f3":0.1,"f12":"NEE_S","f13":106,"f14":"NextEra Energy Inc Corporate Un","f20":9e11,"f100":"-"}]}}`)
		case boardFilters[BoardUS] + "2":
			fmt.Fprint(w, `{"data":{"total":103,"diff":[{"f3":0,"f12":"GONE","f13":106,"f14":"Gone","f20":"-"},
				{"f3":2,"f12":"XOM","f13":106,"f14":"埃克森美孚","f20":4e11,"f100":"能源"}]}}`)
		case boardFilters[BoardHK] + "1":
			fmt.Fprint(w, `{"data":{"total":2,"diff":[
				{"f3":-0.93,"f12":"00700","f13":116,"f14":"腾讯控股","f20":3e12,"f100":"软件服务"},
				{"f3":-0.95,"f12":"80700","f13":116,"f14":"腾讯控股-R","f20":2.6e12,"f100":"软件服务"}]}}`)
		case boardFilters[BoardCN] + "1":
			fmt.Fprint(w, `{"data":{"total":2,"diff":[
				{"f3":-1.6,"f12":"601398","f13":1,"f14":"工商银行","f20":3e12,"f100":"银行Ⅱ"},
				{"f3":0.5,"f12":"300750","f13":0,"f14":"宁德时代","f20":1.2e12,"f100":"电池"}]}}`)
		default:
			t.Errorf("asked %s", r.URL)
		}
	}))
	defer srv.Close()
	e := Eastmoney{HTTP: srv.Client(), Push: srv.URL}
	ctx := context.Background()

	us, err := e.Snapshot(ctx, BoardUS, 500)
	if err != nil {
		t.Fatal(err)
	}
	want := []Stock{
		{ID: "US:AAPL", Code: "AAPL", Name: "苹果", Sector: "信息技术", Last: 250.1, Change: -1.18, Cap: 3.7e12, Amount: 5e10, Turnover: 0.8, PE: 33.2, PB: 50.1, YTD: 12.5},
		{ID: "US:BRK-B", Code: "BRK.B", Name: "伯克希尔-B", Sector: "金融", Last: 480, Change: 0.49, Cap: 1e12, Amount: 2e9, Turnover: 0.2, PB: 1.6, YTD: 3},
		{ID: "US:XOM", Code: "XOM", Name: "埃克森美孚", Sector: "能源", Change: 2, Cap: 4e11},
	}
	if !slices.Equal(us, want) {
		t.Errorf("US board\n got %+v\nwant %+v", us, want)
	}
	if want := []string{boardFilters[BoardUS] + " pn=1", boardFilters[BoardUS] + " pn=2"}; !slices.Equal(asked, want) {
		t.Errorf("asked %q, want the two pages the board has", asked)
	}

	asked = nil
	if top, _ := e.Snapshot(ctx, BoardUS, 1); len(top) != 1 || top[0].ID != "US:AAPL" || len(asked) != 1 {
		t.Errorf("the largest one: %+v after %q, want AAPL from one page", top, asked)
	}
	hk, _ := e.Snapshot(ctx, BoardHK, 300)
	if len(hk) != 1 || hk[0].ID != "HKEX:00700" {
		t.Errorf("Hong Kong %+v, want 00700 alone, its yuan counter left out", hk)
	}
	cn, _ := e.Snapshot(ctx, BoardCN, 500)
	if len(cn) != 2 || cn[0].ID != "SSE:601398" || cn[1].ID != "SZSE:300750" {
		t.Errorf("A shares %+v, want SSE:601398 and SZSE:300750", cn)
	}
}
