package main

import (
	"math"
	"testing"

	"github.com/egoist/mygo/ui"
)

// A phone-wide window keeps the chart usable: the watchlist goes under the
// chart, the top bar drops what only a desktop needs, and dialogs fit.
func TestPhoneLayout(t *testing.T) {
	a := testApp()
	tt := ui.NewTesterWith(a.render, 412, 915, ui.TesterOptions{Dark: true})
	tt.SetTitleBar(ui.TitleBar{Height: tabBarHeight})
	for range 3 {
		tt.Frame()
	}
	if a.plotW < 240 || a.plotH < 300 {
		t.Fatalf("chart is %v x %v on a 412 wide window", a.plotW, a.plotH)
	}
	if a.watchBand.W <= 0 {
		t.Fatal("the watchlist is not under the chart")
	}
	gear, ok := tt.Find("图表设置")
	if !ok || gear.X+gear.W > 412 {
		t.Fatalf("gear is at %+v, off the 412 wide window", gear)
	}
	for _, hidden := range []string{"对比", "回放", "选择布局", "图表截图"} {
		if r, ok := tt.Find(hidden); ok {
			t.Fatalf("%s is still on the phone bar at %+v", hidden, r)
		}
	}
	click(t, tt, "图表设置")
	if !a.dialog {
		t.Fatal("settings did not open")
	}
	close, ok := tt.Find("关闭设置")
	if !ok || close.X < 0 || close.X+close.W > 412 {
		t.Fatalf("settings close is at %+v, outside the window", close)
	}
	if close.W < 36 || close.H < 36 {
		t.Fatalf("settings close is %v x %v, too small for a finger", close.W, close.H)
	}
	for _, label := range []string{"切换品种", "指标", "警报", "工具", "切换周期"} {
		r, ok := tt.Find(label)
		if !ok || r.H < 34 {
			t.Fatalf("phone top bar %s is %+v, too small to tap", label, r)
		}
	}
	page, ok := tt.Find("外观")
	if !ok || page.H < 40 || page.X+page.W > 412 {
		t.Fatalf("settings page button is %+v", page)
	}
	for _, label := range []string{"主题", "标签宽度", "自选列表"} {
		r, ok := tt.Find(label)
		if !ok || r.X < 0 || r.X+r.W > 412 {
			t.Fatalf("settings row %s is %+v, outside the window", label, r)
		}
	}
}

// The drawing tools' column and its buttons grow on a phone, and two
// fingers pinch the chart around them.
func TestPhoneDrawingToolsAndPinch(t *testing.T) {
	a := testApp()
	tt := ui.NewTesterWith(a.render, 412, 915, ui.TesterOptions{Dark: true})
	tt.SetTitleBar(ui.TitleBar{Height: tabBarHeight})
	for range 3 {
		tt.Frame()
	}
	cursor, ok := tt.Find("光标")
	if !ok || cursor.W < 44 || cursor.H < 44 {
		t.Fatalf("phone drawing tool is %+v, want at least 44 x 44", cursor)
	}
	if a.plotW < 200 {
		t.Fatalf("chart is %v wide with the larger tools' column", a.plotW)
	}
	cl := a.activeCell()
	b := cl.bounds
	pinch := func(scale float32) {
		t.Helper()
		want := cl.view.spacing * scale
		at := cl.view.index(a.plotW*0.5, a.plotW, len(cl.bars))
		tt.Pinch(testPoint(b.X+a.plotW*0.5, b.Y+cl.plotH*0.5), scale)
		tt.Frame()
		if math.Abs(float64(cl.view.spacing-want)) > 1e-4 {
			t.Fatalf("pinch by %g: spacing %g, want %g", scale, cl.view.spacing, want)
		}
		if got := cl.view.index(a.plotW*0.5, a.plotW, len(cl.bars)); math.Abs(float64(got-at)) > 1e-6 {
			t.Fatalf("pinch by %g: bar under the fingers moved from %g to %g", scale, at, got)
		}
	}
	pinch(1.5)
	pinch(0.8)
}

// Two fingers landing on the chart end the first finger's press with a
// cancel. mygo's touch layer reports that cancel as a move to the window's
// origin before the PointerCancel, which must not pan the chart.
func TestPhonePinchLandingKeepsTheChartStill(t *testing.T) {
	a := testApp()
	tt := ui.NewTesterWith(a.render, 412, 915, ui.TesterOptions{Dark: true})
	tt.SetTitleBar(ui.TitleBar{Height: tabBarHeight})
	for range 3 {
		tt.Frame()
	}
	cl := a.activeCell()
	b := cl.bounds
	p := testPoint(b.X+a.plotW*0.5, b.Y+cl.plotH*0.5)
	tt.FingerDown(p)
	tt.Frame()
	tt.FingerMove(ui.Point{X: p.X + 30, Y: p.Y})
	tt.Frame()
	before := cl.view
	tt.FingerCancel()
	tt.Frame()
	if cl.view.offset != before.offset || cl.view.spacing != before.spacing {
		t.Fatalf("cancel moved the chart from offset %g spacing %g to offset %g spacing %g", before.offset, before.spacing, cl.view.offset, cl.view.spacing)
	}
}

// A finger dragged on the chart moves the crosshair, not the bars; the
// price readout under it is what a phone user looks at.
func TestPhoneTouchDragMovesCrosshairNotChart(t *testing.T) {
	a := testApp()
	tt := ui.NewTesterWith(a.render, 412, 915, ui.TesterOptions{Dark: true})
	tt.SetTitleBar(ui.TitleBar{Height: tabBarHeight})
	for range 3 {
		tt.Frame()
	}
	cl := a.activeCell()
	b := cl.bounds
	before := cl.view
	beforeBar := cl.hoveredBar.Peek()
	p := testPoint(b.X+a.plotW*0.5, b.Y+cl.plotH*0.5)
	tt.FingerDown(p)
	tt.Frame()
	tt.FingerMove(ui.Point{X: p.X + 60, Y: p.Y + 20})
	tt.Frame()
	if cl.view != before {
		t.Fatalf("touch drag moved the chart from %+v to %+v", before, cl.view)
	}
	if bar := cl.hoveredBar.Peek(); bar == beforeBar || bar < 0 {
		t.Fatalf("touch drag crosshair stayed on bar %d, want a bar under the finger", bar)
	}
	tt.FingerUp(ui.Point{X: p.X + 60, Y: p.Y + 20})
	tt.Frame()
}
