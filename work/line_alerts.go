package main

import (
	"fmt"
	"strings"
	"time"

	"candle/lang"
)

// lineAlertKinds are the drawings whose price can be watched for a crossing:
// horizontal levels and the two-point straight lines.
var lineAlertKinds = map[string]bool{
	"hline": true, "hray": true, "trend": true, "ray": true, "channel": true,
}

// drawingFor finds drawing id on sym, whatever chart is open.
func (a *application) drawingFor(sym string, id int64) *drawing {
	ds := a.set.Drawings[sym]
	for i := range ds {
		if ds[i].ID == id {
			return &ds[i]
		}
	}
	return nil
}

// lineAlertValue is d's price at Unix ms t, for the straight-line drawings
// an alert can watch.
func lineAlertValue(d *drawing, t int64) (float64, bool) {
	if d == nil || !lineAlertKinds[d.Kind] || len(d.Pts) == 0 {
		return 0, false
	}
	if d.Kind == "hline" || d.Kind == "hray" {
		return d.Pts[0].P, true
	}
	if len(d.Pts) < 2 {
		return 0, false
	}
	p0, p1 := d.Pts[0], d.Pts[1]
	if p1.T == p0.T {
		return p1.P, true
	}
	return p0.P + (p1.P-p0.P)*float64(t-p0.T)/float64(p1.T-p0.T), true
}

// lineAlertLevel is what al's drawing is worth now. The current chart's
// newest bar time is used when it is showing the alert's market.
func (a *application) lineAlertLevel(al priceAlert, now time.Time) (float64, bool) {
	t := now.UnixMilli()
	if a.symbol == al.Symbol && len(a.bars) > 0 {
		t = a.bars[len(a.bars)-1].T
	}
	return lineAlertValue(a.drawingFor(al.Symbol, al.DrawingID), t)
}

// lineAlertWords says what a line alert watches: 上穿 / 趋势线 85.00.
func (a *application) lineAlertWords(al priceAlert) (what, level string) {
	what = lang.T(labelOf(alertCondLabels, al.Cond))
	d := a.drawingFor(al.Symbol, al.DrawingID)
	if d == nil {
		return what, lang.T("画线已删除")
	}
	label := lang.T("画线")
	if tool, ok := toolOf(d.Kind); ok {
		label = lang.T(tool.label)
	}
	if d.Kind == "hline" || d.Kind == "hray" {
		label += " " + a.priceText(al.Symbol, d.Pts[0].P)
	}
	return what, label
}

// lineAlertTargetKey is the alert form's key for drawing id.
func lineAlertTargetKey(id int64) string { return fmt.Sprintf("line:%d", id) }

// lineAlertTargetID reads a line alert target key.
func lineAlertTargetID(target string) (int64, bool) {
	if !strings.HasPrefix(target, "line:") {
		return 0, false
	}
	var id int64
	_, err := fmt.Sscan(strings.TrimPrefix(target, "line:"), &id)
	return id, err == nil && id > 0
}

// lineAlertTargets lists the current chart's line drawings an alert can
// watch, for the alert form's target menu.
func (a *application) lineAlertTargets(sym string) []option {
	var out []option
	for _, d := range a.set.Drawings[sym] {
		if !lineAlertKinds[d.Kind] {
			continue
		}
		label := lang.T("画线")
		if tool, ok := toolOf(d.Kind); ok {
			label = lang.T(tool.label)
		}
		if d.Kind == "hline" || d.Kind == "hray" {
			label += " " + a.priceText(sym, d.Pts[0].P)
		}
		out = append(out, option{lineAlertTargetKey(d.ID), lang.F("画线：%s", label)})
	}
	return out
}

// alertLineID reads a line target key, returning 0 when it is not one.
func alertLineID(target string) int64 {
	id, _ := lineAlertTargetID(target)
	return id
}
