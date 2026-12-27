package market

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// Taiwan's shares and index are named TWSE:2330, TPEX:6488 and TWSE:TAIEX:
// their days open at 09:00 on Taipei's clock, they trade 270 minutes, and
// Yahoo's .TW and .TWO are tried for either listing.
func TestTaiwanInstruments(t *testing.T) {
	for _, c := range []struct {
		id, ticker, venue string
		index             bool
	}{
		{"TWSE:2330", "2330.TW", "台湾证券交易所", false},
		{"TPEX:6488", "6488.TWO", "证券柜台买卖中心", false},
		{"TWSE:TAIEX", "^TWII", "台湾证券交易所", true},
	} {
		in, ok := InstrumentOf(c.id)
		if !ok || in.Ticker != c.ticker || in.Venue != c.venue || in.Index != c.index || in.Loc != taipei ||
			in.Currency != "TWD" || in.Tick != 0.01 || !IsTaiwan(c.id) || !IsListed(c.id) {
			t.Fatalf("%s: %+v (ok %v)", c.id, in, ok)
		}
		if in.Minutes() != 270 {
			t.Errorf("%s trades %d minutes", c.id, in.Minutes())
		}
	}
	if _, ok := InstrumentOf("TWSE:ABC"); ok {
		t.Error("TWSE:ABC is not a Taiwan code")
	}
	if IsTaiwan("TADAWUL:2330") || IsTaiwan("US:AAPL") {
		t.Error("another market read as Taiwan's")
	}
	at := time.Date(2026, 12, 24, 10, 0, 0, 0, taipei).UnixMilli()
	if got := (mustInstrument(t, "TWSE:2330")).SessionStart(at); got != time.Date(2026, 12, 24, 9, 0, 0, 0, taipei).UnixMilli() {
		t.Errorf("Taiwan's session starts at %s", time.UnixMilli(got).In(taipei))
	}
}

func mustInstrument(t *testing.T, id string) Instrument {
	t.Helper()
	in, ok := InstrumentOf(id)
	if !ok {
		t.Fatalf("no market %q", id)
	}
	return in
}

// Yahoo's daily and grouped weekly bars for a Taiwan share: days open at
// 09:00 Taipei, weeks count Monday's session.
func TestTaiwanKlinesFromYahoo(t *testing.T) {
	ts := []int64{
		time.Date(2026, 12, 21, 9, 0, 0, 0, taipei).Unix(),
		time.Date(2026, 12, 22, 9, 0, 0, 0, taipei).Unix(),
		time.Date(2026, 12, 23, 9, 0, 0, 0, taipei).Unix(),
	}
	body := chartBody("1d", ts, []float64{1000, 1010, 1020}, []float64{100, 200, 300}, `,"exchangeTimezoneName":"Asia/Taipei"`)
	wts := []int64{
		time.Date(2026, 12, 7, 8, 0, 0, 0, taipei).Unix(),
		time.Date(2026, 12, 14, 8, 0, 0, 0, taipei).Unix(),
		time.Date(2026, 12, 21, 8, 0, 0, 0, taipei).Unix(),
	}
	wbody := chartBody("1wk", wts, []float64{900, 950, 1020}, []float64{10, 20, 30}, `,"exchangeTimezoneName":"Asia/Taipei"`)
	asked := map[string]int{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked[r.URL.Path]++
		if !strings.Contains(r.URL.Path, "2330.TW") {
			http.NotFound(w, r)
			return
		}
		if r.URL.Query().Get("interval") == "1wk" {
			fmt.Fprint(w, string(wbody))
			return
		}
		fmt.Fprint(w, string(body))
	}))
	defer srv.Close()
	tw := Taiwan{HTTP: srv.Client(), Yahoo: Yahoo{HTTP: srv.Client(), Base: srv.URL}}
	end := time.Date(2026, 12, 23, 23, 0, 0, 0, taipei).UnixMilli()

	days, err := tw.Klines(context.Background(), "TWSE:2330", "1d", end, 3)
	if err != nil || len(days) != 3 {
		t.Fatalf("days: %+v, %v", days, err)
	}
	if days[0].T != ts[0]*1000 || days[0].C != 1000 || days[2].C != 1020 || days[2].V != 300 {
		t.Fatalf("days: %+v", days)
	}
	weeks, err := tw.Klines(context.Background(), "TWSE:2330", "1w", end, 2)
	if err != nil || len(weeks) != 2 {
		t.Fatalf("weeks: %+v, %v", weeks, err)
	}
	if w := weeks[1]; w.C != 1020 || w.V != 30 || w.O != 900 && w.O != 1020 {
		t.Fatalf("the week: %+v", w)
	}
	if asked["/v8/finance/chart/2330.TW"] == 0 {
		t.Errorf("Yahoo not asked: %v", asked)
	}
}

// An OTC share asks Yahoo for .TWO first; and a TWSE code Yahoo only lists
// on TPEx (or the other way) is tried again under the other suffix.
func TestTaiwanYahooSuffixes(t *testing.T) {
	ts := []int64{time.Date(2026, 12, 23, 9, 0, 0, 0, taipei).Unix()}
	body := chartBody("1d", ts, []float64{524}, []float64{10}, `,"exchangeTimezoneName":"Asia/Taipei"`)
	var asked []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked = append(asked, r.URL.Path)
		if strings.Contains(r.URL.Path, "8069.TWO") {
			fmt.Fprint(w, string(body))
			return
		}
		http.NotFound(w, r)
	}))
	defer srv.Close()
	tw := Taiwan{HTTP: srv.Client(), Yahoo: Yahoo{HTTP: srv.Client(), Base: srv.URL}}
	end := time.Date(2026, 12, 23, 23, 0, 0, 0, taipei).UnixMilli()
	got, err := tw.klinesDirect(context.Background(), "TWSE:8069", "1d", end, 5)
	if err != nil || len(got) != 1 || got[0].C != 524 {
		t.Fatalf("8069: %+v, %v", got, err)
	}
	if len(asked) < 2 || !strings.HasSuffix(asked[0], "8069.TW") || !strings.HasSuffix(asked[1], "8069.TWO") {
		t.Fatalf("asked %v", asked)
	}
	asked = nil
	got, err = tw.klinesDirect(context.Background(), "TPEX:6488", "1d", end, 5)
	if err == nil && len(got) != 0 {
		t.Fatalf("6488 has no bars in this fake: %+v", got)
	}
	if len(asked) == 0 || !strings.HasSuffix(asked[0], "6488.TWO") {
		t.Fatalf("6488 asked %v", asked)
	}
}

// MIS answers a batch: listed and OTC shares by their channels, TAIEX by
// t00, with the last price, yesterday's close, and volume in lots.
func TestTaiwanMISQuotes(t *testing.T) {
	var asked atomic.Value
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked.Store(r.URL.Query().Get("ex_ch"))
		fmt.Fprint(w, `{"msgArray":[
			{"c":"2330","n":"台積電","z":"2120.0000","y":"2065.0000","o":"2100.0000","h":"2140.0000","l":"2095.0000","v":"13512","t":"13:30:00","d":"20261224","ex":"tse","ch":"2330.tw"},
			{"c":"6488","n":"環球晶","z":"-","y":"516.0000","o":"538.0000","h":"538.0000","l":"516.0000","v":"2979","t":"13:30:00","d":"20261224","ex":"otc","ch":"6488.tw","trade":{"z":"524.0000","t":"13:30:00","v":"2979"}},
			{"c":"t00","n":"發行量加權股價指數","z":"38040.02","y":"37271.13","o":"37460.48","h":"38215.63","l":"37460.48","d":"20261224","t":"13:33:00","ex":"tse","ch":"t00.tw"},
			{"c":"","n":"","z":"-"}]}`)
	}))
	defer srv.Close()
	tw := Taiwan{HTTP: srv.Client(), MISBase: srv.URL + "/getStockInfo.jsp"}
	ids := []string{"TWSE:2330", "TPEX:6488", "TWSE:TAIEX"}
	got, err := tw.Quotes(context.Background(), ids)
	if err != nil || len(got) != 3 {
		t.Fatalf("quotes: %+v, %v", got, err)
	}
	if q := got[0]; q.Symbol != "TWSE:2330" || q.Open != 2065 || q.Last != 2120 || q.QuoteVolume != 2120*13512*1000 {
		t.Errorf("2330: %+v", q)
	}
	if q := got[1]; q.Symbol != "TPEX:6488" || q.Last != 524 || q.Open != 516 || q.QuoteVolume != 524*2979*1000 {
		t.Errorf("6488 (trade.z): %+v", q)
	}
	if q := got[2]; q.Symbol != "TWSE:TAIEX" || q.Last != 38040.02 || q.Open != 37271.13 || q.QuoteVolume != 0 {
		t.Errorf("TAIEX: %+v", q)
	}
	if ch, _ := asked.Load().(string); !strings.Contains(ch, "tse_2330.tw") || !strings.Contains(ch, "otc_6488.tw") || !strings.Contains(ch, "tse_t00.tw") {
		t.Errorf("asked for %q", ch)
	}
}

// MIS's price falls back from z to trade.z, the first bid and yesterday's
// close; "-" and missing fields read as zero.
func TestParseMISRow(t *testing.T) {
	q := parseMISRow(misRow{Code: "2330", Last: "-", Prev: "100", Bid: "101.5_102_103"})
	if q.Last != 101.5 || q.Prev != 100 {
		t.Errorf("bid: %+v", q)
	}
	q = parseMISRow(misRow{Code: "2330", Last: "-", Prev: "100"})
	if q.Last != 100 {
		t.Errorf("close: %+v", q)
	}
	if twTrading(time.Date(2026, 12, 24, 9, 0, 0, 0, taipei)) != true ||
		twTrading(time.Date(2026, 12, 24, 13, 30, 0, 0, taipei)) != false ||
		twTrading(time.Date(2026, 12, 26, 10, 0, 0, 0, taipei)) != false {
		t.Error("trading hours")
	}
}

// The stream of a Taiwan share reads MIS while it trades: a daily bar with
// the exchange's open, high, low and volume so far; five-minute bars with
// the volume added between quotes.
func TestTaiwanStreamFromMIS(t *testing.T) {
	for _, c := range []struct {
		interval string
		wantT    time.Time
		wantO    float64
		wantH    float64
		wantL    float64
		wantC    float64
		wantV    float64
	}{
		{"1d", time.Date(2026, 12, 24, 9, 0, 0, 0, taipei), 2100, 2140, 2095, 2125, 130000},
		{"5m", time.Date(2026, 12, 24, 9, 5, 0, 0, taipei), 2110, 2125, 2110, 2125, 130000},
	} {
		var n atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			i := n.Add(1)
			z, v, t := "2110.0000", "100", "09:05:00"
			if i > 1 {
				z, v, t = "2125.0000", "130", "09:05:10"
			}
			fmt.Fprintf(w, `{"msgArray":[{"c":"2330","n":"台積電","z":%q,"y":"2065","o":"2100","h":"2140","l":"2095","v":%q,"t":%q,"d":"20261224","ex":"tse","ch":"2330.tw"}]}`, z, v, t)
		}))
		tw := Taiwan{HTTP: srv.Client(), MISBase: srv.URL + "/getStockInfo.jsp", Every: time.Millisecond}
		ctx, cancel := context.WithCancel(context.Background())
		var got []Bar
		err := tw.Stream(ctx, "TWSE:2330", c.interval, func(b Bar, _ bool, _ int64) {
			got = append(got, b)
			if len(got) == 2 {
				cancel()
			}
		})
		srv.Close()
		if err != context.Canceled && err != nil {
			t.Fatalf("%s: %v", c.interval, err)
		}
		if len(got) < 2 {
			t.Fatalf("%s: %d bars", c.interval, len(got))
		}
		b := got[1]
		if b.T != c.wantT.UnixMilli() || b.O != c.wantO || b.H != c.wantH || b.L != c.wantL || b.C != c.wantC || b.V != c.wantV {
			t.Errorf("%s: %+v, want %+v", c.interval, b, c)
		}
	}
}

// TWList merges TWSE's and TPEx's lists in code order, TWSE first when both
// list a code, and names them TWSE:2330 and TPEX:6488.
func TestParseTWList(t *testing.T) {
	twse := []byte(`[{"Code":"2330","Name":"台積電"},{"Code":"0050","Name":"元大台灣50"},{"Code":"2330","Name":"duplicate"},
		{"Code":"ABC","Name":"not a code"},{"Code":"6488","Name":"TWSE's 6488"}]`)
	tpex := []byte(`[{"SecuritiesCompanyCode":"6488","CompanyName":"環球晶"},{"SecuritiesCompanyCode":"8069","CompanyName":"元太"}]`)
	list, err := ParseTWList(twse, tpex)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, in := range list {
		got = append(got, in.ID+" "+in.Name+" "+in.Alias+" "+in.Venue)
	}
	want := []string{
		"TWSE:0050 元大台灣50 元大台灣50 台湾证券交易所",
		"TWSE:2330 台積電 台積電 台湾证券交易所",
		"TWSE:6488 TWSE's 6488 TWSE's 6488 台湾证券交易所",
		"TPEX:8069 元太 元太 证券柜台买卖中心",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("list:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	if list[1].Ticker != "2330.TW" || list[3].Ticker != "8069.TWO" {
		t.Errorf("tickers: %s %s", list[1].Ticker, list[3].Ticker)
	}
	// TWList's own cache format holds both exchanges' answers.
	cache, _ := json.Marshal(map[string]json.RawMessage{"twse": twse, "tpex": tpex})
	if again, err := ParseTWListCache(cache); err != nil || len(again) != len(list) {
		t.Fatalf("cache: %d, %v", len(again), err)
	}
	if _, err := ParseTWList(nil, nil); err == nil {
		t.Error("an empty list was accepted")
	}
}
