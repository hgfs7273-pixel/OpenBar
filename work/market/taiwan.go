package market

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Taiwan reads the Taipei Exchange's and Taiwan Stock Exchange's shares
// (TWSE:2330, TPEX:6488) and the TAIEX (TWSE:TAIEX) from the exchanges' own
// MIS at mis.twse.com.tw, a few seconds late, and their days, minutes and
// history from Yahoo (.TW and .TWO, the other tried when one has no such
// symbol). The shares trade from 09:00 to 13:30 on Taipei's clock, Monday
// to Friday.
//
// The MIS answers a batch of symbols at once (code, name, last price,
// yesterday's close, the day's open, high and low, volume in lots of a
// thousand shares, five levels of bids and asks) and an index without a
// volume. Its endpoint is not a published API and can change or throttle
// without notice.
type Taiwan struct {
	HTTP    *http.Client
	Yahoo   Yahoo         // the history, days and minutes, and quotes when MIS has none
	MISBase string        // the MIS endpoint, "" for TWSE's; for the tests
	Every   time.Duration // how often Stream and Watch ask while Taiwan trades; 0, 5 seconds
}

var _ Feed = Taiwan{}

const twMISBase = "https://mis.twse.com.tw/stock/api/getStockInfo.jsp"

// misChannels are in's channels at mis.twse.com.tw: a listed share under
// tse_, an OTC one under otc_ (both asked for a share, whichever lists
// it), the TAIEX under tse_t00.
func (t Taiwan) misChannels(in Instrument) []string {
	if in.Index {
		if in.ID == "TWSE:TAIEX" {
			return []string{"tse_t00.tw"}
		}
		return nil
	}
	return []string{"tse_" + in.Code + ".tw", "otc_" + in.Code + ".tw"}
}

func (t Taiwan) yahoos() Yahoo {
	y := t.Yahoo
	if y.HTTP == nil {
		y.HTTP = t.HTTP
	}
	return y
}

func (t Taiwan) market(symbol string) (Instrument, error) {
	in, ok := InstrumentOf(symbol)
	if !ok || !IsTaiwan(symbol) {
		return Instrument{}, fmt.Errorf("taiwan: no market %q", symbol)
	}
	return in, nil
}

// twTrading is whether Taiwan's exchanges trade at t.
func twTrading(t time.Time) bool {
	n := t.In(taipei)
	if wd := n.Weekday(); wd == time.Saturday || wd == time.Sunday {
		return false
	}
	tod := n.Sub(time.Date(n.Year(), n.Month(), n.Day(), 0, 0, 0, 0, taipei))
	return tod >= hm(9, 0) && tod < hm(13, 30)
}

func (t Taiwan) pace(now time.Time) time.Duration {
	every := cmp.Or(t.Every, 5*time.Second)
	if twTrading(now) {
		return every
	}
	return 6 * every
}

// twYahooTickers is the Yahoo symbols to ask for in, its own suffix first:
// TWSE's shares .TW (TPEx's .TWO), then the other.
func twYahooTickers(in Instrument) []string {
	switch {
	case strings.HasSuffix(in.Ticker, ".TWO"):
		return []string{in.Ticker, strings.TrimSuffix(in.Ticker, ".TWO") + ".TW"}
	case strings.HasSuffix(in.Ticker, ".TW"):
		return []string{in.Ticker, strings.TrimSuffix(in.Ticker, ".TW") + ".TWO"}
	}
	return []string{in.Ticker}
}

// twBase is Taiwan's bars of a single interval of a single market, for
// groupings of days into weeks and months.
type twBase struct {
	t      Taiwan
	symbol string
	Feed
}

func (b twBase) Klines(ctx context.Context, _, interval string, end int64, limit int) ([]Bar, error) {
	return b.t.klinesDirect(ctx, b.symbol, interval, end, limit)
}

func (b twBase) Stream(ctx context.Context, _, interval string, fn func(bar Bar, closed bool, at int64)) error {
	return b.t.streamBase(ctx, b.symbol, interval, fn)
}

// Klines returns up to limit bars of interval opening at or before end,
// oldest first: days, weeks and months from Yahoo, grouped in Taipei for
// longer ones, and minutes and hours from Yahoo too.
func (t Taiwan) Klines(ctx context.Context, symbol, interval string, end int64, limit int) ([]Bar, error) {
	in, err := t.market(symbol)
	if err != nil {
		return nil, err
	}
	if g, ok := in.grouping(interval); ok {
		return g.klines(ctx, twBase{t: t, symbol: symbol}, symbol, end, limit, 5000)
	}
	return t.klinesDirect(ctx, symbol, interval, end, limit)
}

// klinesDirect returns in's own bars of interval from Yahoo, trying the
// other listing's suffix when the first has no such symbol.
func (t Taiwan) klinesDirect(ctx context.Context, symbol, interval string, end int64, limit int) ([]Bar, error) {
	in, err := t.market(symbol)
	if err != nil {
		return nil, err
	}
	y := t.yahoos()
	tickers := twYahooTickers(in)
	var firstErr error
	for i, ticker := range tickers {
		cur := in
		cur.Ticker = ticker
		bars, err := y.klinesDirect(ctx, cur, interval, end, limit)
		if err == nil && (len(bars) > 0 || i == len(tickers)-1) {
			return bars, nil
		}
		if err != nil && firstErr == nil {
			firstErr = err
		}
	}
	if firstErr != nil {
		return nil, firstErr
	}
	return nil, nil
}

// misRow is a row of MIS's msgArray.
type misRow struct {
	Code  string `json:"c"`
	Name  string `json:"n"`
	Last  string `json:"z"`
	Prev  string `json:"y"`
	Open  string `json:"o"`
	High  string `json:"h"`
	Low   string `json:"l"`
	Vol   string `json:"v"`
	Time  string `json:"t"`
	Date  string `json:"d"`
	Ex    string `json:"ex"`
	Ch    string `json:"ch"`
	Bid   string `json:"b"`
	Trade *struct {
		Z string `json:"z"`
		T string `json:"t"`
		V string `json:"v"`
	} `json:"trade"`
}

// misQuote is one MIS row read as numbers: the last price (z, trade.z,
// the first bid, or yesterday's close), the previous close, the day's
// open, high and low, the cumulative volume in lots, and when the day is.
type misQuote struct {
	Last, Prev, Open, High, Low, Lots float64
	Date, Time                        string
	Code, Name, Ex                    string
}

func misNum(s string) float64 {
	v, err := strconv.ParseFloat(strings.TrimSpace(s), 64)
	if err != nil {
		return 0
	}
	return v
}

// firstNum is the first number in s, fields separated by _ (MIS's five
// levels: "2125.0000_2130.0000_...").
func firstNum(s string) float64 {
	first, _, _ := strings.Cut(s, "_")
	return misNum(first)
}

func parseMISRow(r misRow) misQuote {
	q := misQuote{Code: strings.TrimSpace(r.Code), Name: strings.TrimSpace(r.Name), Ex: strings.ToLower(strings.TrimSpace(r.Ex)),
		Date: strings.TrimSpace(r.Date), Time: strings.TrimSpace(r.Time),
		Prev: misNum(r.Prev), Open: misNum(r.Open), High: misNum(r.High), Low: misNum(r.Low), Lots: misNum(r.Vol)}
	q.Last = misNum(r.Last)
	if q.Last <= 0 && r.Trade != nil {
		q.Last = misNum(r.Trade.Z)
		if q.Time == "" || q.Time == "-" {
			q.Time = strings.TrimSpace(r.Trade.T)
		}
	}
	if q.Last <= 0 {
		q.Last = firstNum(r.Bid)
	}
	if q.Last <= 0 {
		q.Last = q.Prev
	}
	return q
}

// misURL is the MIS address asking for channels at base.
func misURL(base string, channels []string) string {
	return cmp.Or(base, twMISBase) + "?ex_ch=" + url.QueryEscape(strings.Join(channels, "|")) + "&json=1&delay=0"
}

// misRows asks MIS for the symbols' channels, a batch at a time, and maps
// each answer back to the symbol asked for.
func (t Taiwan) misRows(ctx context.Context, ids []string) (map[string]misQuote, error) {
	out := map[string]misQuote{}
	const batch = 25
	var firstErr error
	for start := 0; start < len(ids); start += batch {
		chunk := ids[start:min(start+batch, len(ids))]
		byChannel := map[string]string{}
		byCode := map[string]string{}
		var channels []string
		for _, id := range chunk {
			in, ok := InstrumentOf(id)
			if !ok || !IsTaiwan(id) {
				continue
			}
			for _, ch := range t.misChannels(in) {
				if _, dup := byChannel[ch]; !dup {
					byChannel[ch] = id
					channels = append(channels, ch)
				}
			}
			if !in.Index {
				byCode[in.Code] = id
			}
		}
		if len(channels) == 0 {
			continue
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, misURL(t.MISBase, channels), nil)
		if err != nil {
			return nil, err
		}
		req.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64)")
		req.Header.Set("Referer", "https://mis.twse.com.tw/stock/index.jsp")
		body, err := send(t.HTTP, req)
		if err != nil {
			if firstErr == nil {
				firstErr = fmt.Errorf("taiwan MIS: %w", err)
			}
			continue
		}
		var r struct {
			MsgArray []misRow `json:"msgArray"`
		}
		if err := json.Unmarshal(body, &r); err != nil {
			if firstErr == nil {
				firstErr = fmt.Errorf("taiwan MIS: %w", err)
			}
			continue
		}
		for _, row := range r.MsgArray {
			q := parseMISRow(row)
			if q.Code == "" && q.Name == "" {
				continue
			}
			ch := strings.TrimSpace(row.Ch)
			ex := q.Ex
			if ex == "" {
				ex = "tse"
			}
			if ch == "" && q.Code != "" {
				ch = q.Code + ".tw"
			}
			id, ok := byChannel[ex+"_"+ch]
			if !ok && q.Code != "" {
				id, ok = byCode[q.Code]
				// A code asked as TWSE that MIS lists on TPEx (or the
				// other way) is still that code's symbol.
			}
			if !ok {
				continue
			}
			out[id] = q
		}
	}
	if len(out) == 0 && firstErr != nil {
		return nil, firstErr
	}
	return out, nil
}

// Quotes are the last prices of ids from MIS: yesterday's close as the
// open, and the day's traded value as each one's day volume.
func (t Taiwan) Quotes(ctx context.Context, ids []string) ([]Ticker, error) {
	rows, err := t.misRows(ctx, ids)
	if err != nil {
		return nil, err
	}
	var out []Ticker
	for _, id := range ids {
		q, ok := rows[id]
		if !ok || q.Last <= 0 {
			continue
		}
		in, _ := InstrumentOf(id)
		v := q.Lots * 1000 // MIS counts lots of a thousand shares
		if in.Index {
			v = 0
		}
		out = append(out, Ticker{Symbol: id, Open: q.Prev, Last: q.Last, QuoteVolume: q.Last * v})
	}
	return out, nil
}

// Symbols are Taiwan's markets as OpenBar lists them; shares' names come
// from the exchanges' lists (TWList).
func (t Taiwan) Symbols(ctx context.Context, names ...string) ([]Symbol, error) {
	var out []Symbol
	for _, n := range names {
		in, err := t.market(n)
		if err != nil {
			return nil, err
		}
		out = append(out, Symbol{Name: in.ID, Base: in.Code, Tick: in.Tick, Desc: in.Name})
	}
	return out, nil
}

// Watch passes on the prices of symbols as often as Taiwan trades, from
// MIS, until ctx ends or no answer comes.
func (t Taiwan) Watch(ctx context.Context, symbols []string, fn func(Ticker)) error {
	var delay pollDelay
	for {
		got, err := t.Quotes(ctx, symbols)
		if err != nil {
			return err
		}
		for _, tk := range got {
			fn(tk)
		}
		if err := delay.wait(ctx, t.pace(time.Now())); err != nil {
			return err
		}
	}
}

// misTime is the Taipei time of a MIS day (20261224) and time (13:30:00).
func misTime(day, clock string) (time.Time, bool) {
	if len(day) != 8 {
		return time.Time{}, false
	}
	y, err1 := strconv.Atoi(day[:4])
	m, err2 := strconv.Atoi(day[4:6])
	d, err3 := strconv.Atoi(day[6:])
	if err1 != nil || err2 != nil || err3 != nil {
		return time.Time{}, false
	}
	if len(clock) < 5 || clock[2] != ':' {
		clock = "09:00:00"
	}
	h, _ := strconv.Atoi(clock[:2])
	mi, _ := strconv.Atoi(clock[3:5])
	s := 0
	if len(clock) >= 8 {
		s, _ = strconv.Atoi(clock[6:8])
	}
	return time.Date(y, time.Month(m), d, h, mi, s, 0, taipei), true
}

// twBucket is when the bar of iv holding at opens: minutes and hours from
// 09:00, a day's at 09:00 on its date.
func twBucket(in Instrument, at time.Time, iv Interval) int64 {
	n := at.In(taipei)
	day := time.Date(n.Year(), n.Month(), n.Day(), 0, 0, 0, 0, taipei)
	if !iv.Intraday() {
		return day.Add(in.Opens).UnixMilli()
	}
	tod := n.Sub(day)
	// Minutes after 13:30 are the closing bar's.
	tod = min(max(tod, hm(9, 0)), hm(13, 30)-time.Millisecond)
	step := time.Duration(iv.Ms()) * time.Millisecond
	return day.Add(hm(9, 0) + (tod-hm(9, 0))/step*step).UnixMilli()
}

// Stream follows a Taiwan market: its day or its minutes from MIS while
// Taiwan trades (every five seconds), every half minute otherwise, so that
// a closed market has its last bar. When MIS answers nothing at first, the
// stream falls back to Yahoo's.
func (t Taiwan) Stream(ctx context.Context, symbol, interval string, fn func(bar Bar, closed bool, at int64)) error {
	in, err := t.market(symbol)
	if err != nil {
		return err
	}
	if _, ok := ParseInterval(interval); !ok {
		return fmt.Errorf("taiwan: no bars of %q", interval)
	}
	if g, ok := in.grouping(interval); ok {
		return g.stream(ctx, twBase{t: t, symbol: symbol}, symbol, fn)
	}
	return t.streamBase(ctx, symbol, interval, fn)
}

// streamBase is Stream's loop for one interval, from MIS.
func (t Taiwan) streamBase(ctx context.Context, symbol, interval string, fn func(bar Bar, closed bool, at int64)) error {
	in, err := t.market(symbol)
	if err != nil {
		return err
	}
	iv, ok := ParseInterval(interval)
	if !ok {
		return fmt.Errorf("taiwan: no bars of %q", interval)
	}
	y := t.yahoos()
	fallback := func() error {
		if p, ok := y.plan(in, iv.Key()); ok {
			return y.streamPlan(ctx, in, p, fn)
		}
		return nil
	}
	var delay pollDelay
	first := true
	var lastDay string
	var lastLots float64
	// The current minute or hour bar, made of the quotes seen in it.
	var open, high, low float64
	var curKey int64
	var curVol float64
	for {
		now := time.Now()
		rows, err := t.misRows(ctx, []string{symbol})
		if err != nil {
			if first { // MIS has nothing: Yahoo's bars instead
				return fallback()
			}
			return err
		}
		q, ok := rows[symbol]
		if !ok || q.Last <= 0 {
			if first {
				return fallback()
			}
			if err := delay.wait(ctx, t.pace(now)); err != nil {
				return err
			}
			continue
		}
		first = false
		at, ok := misTime(q.Date, q.Time)
		if !ok {
			at = now
		}
		scale := 1000.0 // MIS's lots are a thousand shares
		if in.Index {
			scale = 0
		}
		var bar Bar
		if !iv.Intraday() {
			// The day bar carries the exchange's own open, high, low and the
			// day's volume so far.
			bar = Bar{T: twBucket(in, at, iv), O: q.Open, H: q.High, L: q.Low, C: q.Last, V: q.Lots * scale}
			if bar.O <= 0 {
				bar.O = q.Last
			}
			if bar.H <= 0 {
				bar.H = bar.O
			}
			if bar.L <= 0 {
				bar.L = bar.O
			}
			bar.H, bar.L = max(bar.H, bar.O, bar.C), min(bar.L, bar.O, bar.C)
		} else {
			if q.Date != lastDay {
				lastDay, lastLots, curKey, curVol = q.Date, 0, 0, 0
			}
			key := twBucket(in, at, iv)
			delta := max(q.Lots-lastLots, 0) * scale
			lastLots = max(q.Lots, lastLots)
			if key != curKey {
				curKey, open, high, low, curVol = key, q.Last, q.Last, q.Last, delta
			} else {
				high, low, curVol = max(high, q.Last), min(low, q.Last), curVol+delta
			}
			bar = Bar{T: key, O: open, H: high, L: low, C: q.Last, V: curVol}
		}
		fn(bar, false, now.UnixMilli())
		if err := delay.wait(ctx, t.pace(now)); err != nil {
			return err
		}
	}
}

// ErrTwList is returned when a Taiwan list has no securities in it.
var ErrTwList = errors.New("no securities in the list")

// twListRow is one security of either exchange's list.
type twListRow struct {
	Code string
	Name string
}

// ParseTWList reads the two lists OpenBar's Taiwan directory is made of:
// TWSE's STOCK_DAY_ALL and TPEx's mainboard quotes, merged in code order
// with TWSE's first where both list a code.
func ParseTWList(twse, tpex []byte) ([]Instrument, error) {
	var out []Instrument
	if len(twse) > 0 {
		list, err := ParseTWSEList(twse)
		if err != nil {
			return nil, err
		}
		out = append(out, list...)
	}
	if len(tpex) > 0 {
		list, err := ParseTPExList(tpex)
		if err != nil {
			return nil, err
		}
		out = append(out, list...)
	}
	if len(out) == 0 {
		return nil, ErrTwList
	}
	seen := map[string]bool{}
	merged := out[:0]
	for _, in := range out {
		if !seen[in.Code] {
			seen[in.Code] = true
			merged = append(merged, in)
		}
	}
	out = merged
	slices.SortFunc(out, func(a, b Instrument) int { return cmp.Compare(a.Code, b.Code) })
	return out, nil
}

// ParseTWSEList reads TWSE's STOCK_DAY_ALL: Code, Name.
func ParseTWSEList(data []byte) ([]Instrument, error) {
	var rows []struct {
		Code string `json:"Code"`
		Name string `json:"Name"`
	}
	if err := json.Unmarshal(data, &rows); err != nil {
		return nil, fmt.Errorf("not TWSE's list: %w", err)
	}
	out := make([]twListRow, 0, len(rows))
	for _, r := range rows {
		out = append(out, twListRow{r.Code, r.Name})
	}
	return twInstruments("TWSE", out), nil
}

// ParseTPExList reads TPEx's tpex_mainboard_quotes: SecuritiesCompanyCode,
// CompanyName.
func ParseTPExList(data []byte) ([]Instrument, error) {
	var rows []struct {
		Code string `json:"SecuritiesCompanyCode"`
		Name string `json:"CompanyName"`
	}
	if err := json.Unmarshal(data, &rows); err != nil {
		return nil, fmt.Errorf("not TPEx's list: %w", err)
	}
	out := make([]twListRow, 0, len(rows))
	for _, r := range rows {
		out = append(out, twListRow{r.Code, r.Name})
	}
	return twInstruments("TPEX", out), nil
}

func twInstruments(ex string, rows []twListRow) []Instrument {
	out := make([]Instrument, 0, len(rows))
	for _, r := range rows {
		code, name := strings.TrimSpace(r.Code), strings.TrimSpace(r.Name)
		if !twCode(code) || name == "" {
			continue
		}
		in := twStock(ex, code)
		in.Name, in.Alias = name, name
		out = append(out, in)
	}
	return out
}

// TWList downloads TWSE's and TPEx's lists of securities for ParseTWList,
// keeping both exchanges' answers in one JSON object as the cache holds
// them (ParseTWListCache reads it).
func TWList(ctx context.Context, c *http.Client) ([]byte, error) {
	twse, err := get(ctx, c, "https://openapi.twse.com.tw/v1/exchangeReport/STOCK_DAY_ALL")
	if err != nil {
		return nil, fmt.Errorf("TWSE list: %w", err)
	}
	tpex, err := get(ctx, c, "https://www.tpex.org.tw/openapi/v1/tpex_mainboard_quotes")
	if err != nil {
		return nil, fmt.Errorf("TPEx list: %w", err)
	}
	list := struct {
		TWSE json.RawMessage `json:"twse"`
		TPEx json.RawMessage `json:"tpex"`
	}{TWSE: twse, TPEx: tpex}
	out, err := json.Marshal(list)
	if err != nil {
		return nil, err
	}
	if _, err := ParseTWListCache(out); err != nil {
		return nil, err
	}
	return out, nil
}

// ParseTWListCache reads what TWList downloads: both exchanges' lists in
// one JSON object.
func ParseTWListCache(data []byte) ([]Instrument, error) {
	var list struct {
		TWSE json.RawMessage `json:"twse"`
		TPEx json.RawMessage `json:"tpex"`
	}
	if err := json.Unmarshal(data, &list); err != nil || len(list.TWSE) == 0 && len(list.TPEx) == 0 {
		return nil, fmt.Errorf("not Taiwan's lists")
	}
	return ParseTWList(list.TWSE, list.TPEx)
}
