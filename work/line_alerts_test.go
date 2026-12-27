package main

import (
	"strings"
	"testing"
	"time"
)

func TestLineAlertValue(t *testing.T) {
	hline := drawing{Kind: "hline", Pts: []point{{P: 120}}}
	if v, ok := lineAlertValue(&hline, 999); !ok || v != 120 {
		t.Fatalf("hline = %v %v", v, ok)
	}
	trend := drawing{Kind: "trend", Pts: []point{{T: 1000, P: 100}, {T: 2000, P: 200}}}
	if v, ok := lineAlertValue(&trend, 1500); !ok || v != 150 {
		t.Fatalf("trend = %v %v", v, ok)
	}
	if _, ok := lineAlertValue(&drawing{Kind: "rect", Pts: trend.Pts}, 1500); ok {
		t.Fatal("rect is not a line alert")
	}
}

func TestLineAlertFires(t *testing.T) {
	a := testApp()
	a.set.Drawings = map[string][]drawing{a.symbol: {{ID: 7, Kind: "hline", Pts: []point{{P: 100}}}}}
	var desk []string
	a.notifyDesktop = func(title, body string) { desk = append(desk, body) }
	a.addAlert(priceAlert{Symbol: a.symbol, DrawingID: 7, Cond: "up", Once: true})
	a.checkAlerts(a.symbol, 90)
	a.checkAlerts(a.symbol, 100)
	if len(desk) != 1 || !strings.Contains(desk[0], "水平线") {
		t.Fatalf("line alert did not fire as a line: %v", desk)
	}
	if a.set.Alerts[0].Active {
		t.Fatal("once alert stayed active")
	}
	// A deleted drawing stops the alert rather than firing at zero.
	a.set.Drawings[a.symbol] = nil
	a.addAlert(priceAlert{Symbol: a.symbol, DrawingID: 7, Cond: "cross"})
	a.checkAlerts(a.symbol, 90)
	a.checkAlerts(a.symbol, 110)
	if len(desk) != 1 {
		t.Fatalf("deleted line fired: %v", desk)
	}
}

func TestLineAlertFromForm(t *testing.T) {
	a := testApp()
	a.set.Drawings = map[string][]drawing{a.symbol: {{ID: 9, Kind: "trend", Pts: []point{{T: 1, P: 100}, {T: 2, P: 200}}}}}
	opts := a.alertTargets(a.symbol)
	found := false
	for _, o := range opts {
		if o.key == "line:9" {
			found = true
		}
	}
	if !found {
		t.Fatalf("line target missing from %+v", opts)
	}
	a.af = alertForm{symbol: a.symbol, target: "price", cond: "cross", repeat: true}
	a.pickAlertTarget("line:9")
	a.af.cond = "up"
	a.submitAlert()
	if len(a.set.Alerts) != 1 || a.set.Alerts[0].DrawingID != 9 || a.set.Alerts[0].Cond != "up" {
		t.Fatalf("alert %+v", a.set.Alerts)
	}
	if text := a.alertText(a.set.Alerts[0]); !strings.Contains(text, "趋势线") {
		t.Fatalf("alert text %q", text)
	}
	a.editAlert(a.set.Alerts[0])
	if a.af.target != "line:9" {
		t.Fatalf("edit target %q", a.af.target)
	}
	a.af.cond = "down"
	a.saveEditedAlert()
	if a.set.Alerts[0].Cond != "down" || a.set.Alerts[0].DrawingID != 9 {
		t.Fatalf("edited alert %+v", a.set.Alerts[0])
	}
	_ = time.Now()
}
