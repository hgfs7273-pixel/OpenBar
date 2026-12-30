package main

import (
	"math"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"candle/lang"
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

// A fast finger drag pans the chart in any direction; a long press puts up
// the crosshair, which follows the finger's motion, stays when it lifts, and
// goes on a quick tap.
func TestPhoneTouchDragPansAndLongPressLooks(t *testing.T) {
	a := testApp()
	tt := ui.NewTesterWith(a.render, 412, 915, ui.TesterOptions{Dark: true})
	tt.SetTitleBar(ui.TitleBar{Height: tabBarHeight})
	for range 3 {
		tt.Frame()
	}
	cl := a.activeCell()
	b := cl.bounds
	p := testPoint(b.X+a.plotW*0.5, b.Y+cl.plotH*0.5)

	// 1. Moving more than 8px right away drags the bars, sideways and up/down.
	before, beforeLo, beforeHi := cl.view, a.scale.lo, a.scale.hi
	tt.FingerDown(p)
	tt.Frame()
	tt.FingerMove(ui.Point{X: p.X + 60, Y: p.Y + 30})
	tt.Frame()
	tt.FingerUp(ui.Point{X: p.X + 60, Y: p.Y + 30})
	tt.Frame()
	if cl.view == before {
		t.Fatalf("fast drag did not pan the chart: %+v", cl.view)
	}
	if !a.scale.manual || a.scale.lo == beforeLo && a.scale.hi == beforeHi {
		t.Fatalf("fast drag did not move prices: manual=%v %v..%v (was %v..%v)", a.scale.manual, a.scale.lo, a.scale.hi, beforeLo, beforeHi)
	}
	if a.cross.from == cl {
		t.Fatal("fast drag left the crosshair on")
	}

	// 2. Holding still for 0.5s raises the crosshair where the finger is.
	view, scale := cl.view, a.scale
	p = testPoint(b.X+a.plotW*0.4, b.Y+cl.plotH*0.4)
	tt.FingerDown(p)
	tt.Frame()
	if a.cross.from == cl {
		t.Fatal("crosshair appeared before the 0.5s hold")
	}
	tt.Advance(500 * time.Millisecond)
	tt.Frame()
	if a.cross.from != cl {
		t.Fatal("long press did not raise the crosshair")
	}
	if cl.view != view || a.scale != scale {
		t.Fatalf("long press moved the chart: %+v %+v", cl.view, a.scale)
	}
	// The crosshair follows the finger's motion from where it was, not the
	// finger's place.
	iv := a.intervalMs()
	holdT := a.cross.t
	tt.FingerMove(ui.Point{X: p.X + 40, Y: p.Y + 10})
	tt.Frame()
	want := int64(float64(40/cl.view.spacing) * float64(iv))
	if dt := a.cross.t - holdT; dt < want-2*iv || dt > want+2*iv {
		t.Fatalf("crosshair moved %dms for a 40px drag, want about %dms", dt, want)
	}
	// 3. Lifting the finger keeps the crosshair.
	tt.FingerUp(ui.Point{X: p.X + 40, Y: p.Y + 10})
	tt.Frame()
	if a.cross.from != cl {
		t.Fatal("crosshair went away when the finger lifted")
	}
	keptT, keptPrice := a.cross.t, a.cross.price
	// A fresh touch elsewhere does not jump the crosshair to the finger.
	far := testPoint(b.X+a.plotW*0.85, b.Y+cl.plotH*0.75)
	tt.FingerDown(far)
	tt.Frame()
	if a.cross.t != keptT || a.cross.price != keptPrice {
		t.Fatalf("crosshair jumped to the new touch: t %d→%d price %v→%v", keptT, a.cross.t, keptPrice, a.cross.price)
	}
	// Moving while looking moves the crosshair, never the chart.
	view, scale = cl.view, a.scale
	tt.FingerMove(ui.Point{X: far.X - 24, Y: far.Y - 12})
	tt.Frame()
	if cl.view != view || a.scale != scale {
		t.Fatalf("moving the look crosshair moved the chart: %+v", cl.view)
	}
	if a.cross.t >= keptT {
		t.Fatalf("leftward finger motion did not move the crosshair left: %d → %d", keptT, a.cross.t)
	}
	// 4. Lifting after a real motion keeps it; a quick tap cancels it.
	tt.FingerUp(ui.Point{X: far.X - 24, Y: far.Y - 12})
	tt.Frame()
	if a.cross.from != cl {
		t.Fatal("crosshair went away after moving it")
	}
	// The tap jitters by a few pixels, as a finger does on a phone: the
	// path is longer than 8px but the finger never leaves the spot.
	tt.FingerDown(far)
	tt.Frame()
	for _, off := range []float32{2, -2, 2, -2, 2, -2, 0} {
		tt.FingerMove(ui.Point{X: far.X + off, Y: far.Y + off})
		tt.Frame()
	}
	tt.FingerUp(far)
	tt.Frame()
	if a.cross.from == cl {
		t.Fatal("quick tap did not cancel the crosshair")
	}
	// 5. After cancelling, a fast drag pans the chart again.
	before = cl.view
	tt.FingerDown(p)
	tt.Frame()
	tt.FingerMove(ui.Point{X: p.X + 50, Y: p.Y})
	tt.Frame()
	tt.FingerUp(ui.Point{X: p.X + 50, Y: p.Y})
	tt.Frame()
	if cl.view == before {
		t.Fatal("fast drag after cancelling the crosshair did not pan the chart")
	}
}

// A quick double tap on a phone chart opens the chart's menu at the tapped
// point; a single tap, two slow taps and a long press do not.
func TestPhoneDoubleTapOpensChartMenu(t *testing.T) {
	a := testApp()
	tt := ui.NewTesterWith(a.render, 412, 915, ui.TesterOptions{Dark: true})
	tt.SetTitleBar(ui.TitleBar{Height: tabBarHeight})
	for range 3 {
		tt.Frame()
	}
	cl := a.activeCell()
	b := cl.bounds
	p := testPoint(b.X+a.plotW*0.4, b.Y+80)
	tap := func(p ui.Point) {
		t.Helper()
		tt.FingerDown(p)
		tt.Frame()
		tt.FingerUp(p)
		tt.Frame()
	}
	menuItem := func() (ui.AccessInfo, bool) {
		return tt.AccessByRole(ui.RoleMenuItem, lang.T("重置图表"))
	}

	// One tap does nothing; a second tap after the double-tap delay is
	// just another single tap.
	tap(p)
	if _, ok := menuItem(); ok {
		t.Fatal("one tap opened the chart menu")
	}
	tt.Advance(400 * time.Millisecond)
	tap(p)
	if _, ok := menuItem(); ok {
		t.Fatal("two slow taps opened the chart menu")
	}

	// A quick double tap opens the menu by the tapped point.
	tt.Advance(400 * time.Millisecond)
	tap(p)
	tap(p)
	item, ok := menuItem()
	if !ok {
		t.Fatal("double tap did not open the chart menu")
	}
	menu, ok := tt.AccessByRole(ui.RoleMenu, "")
	if !ok {
		t.Fatal("the chart menu has no menu panel")
	}
	if math.Abs(float64(menu.Bounds.X-p.X)) > 2 || menu.Bounds.Y < p.Y || menu.Bounds.Y > p.Y+20 {
		t.Fatalf("menu at %+v, want it by the double tap at %+v", menu.Bounds, p)
	}
	if menu.Bounds.X < 0 || menu.Bounds.X+menu.Bounds.W > 412 || menu.Bounds.Y+menu.Bounds.H > 915 {
		t.Fatalf("menu at %+v is off the 412 x 915 window", menu.Bounds)
	}

	// Choosing an item runs it and closes the menu.
	cl.view.offset = -50
	tt.Frame()
	tt.ClickAt(item.Bounds.Center())
	tt.Frame()
	if _, ok := menuItem(); ok {
		t.Fatal("the chart menu stayed open after choosing an item")
	}
	if cl.view.offset != a.home() {
		t.Fatalf("重置图表 left offset at %v, want %v", cl.view.offset, a.home())
	}

	// The menu opens again on another double tap, and a press elsewhere
	// closes it.
	tt.Advance(400 * time.Millisecond)
	tap(p)
	tap(p)
	if _, ok := menuItem(); !ok {
		t.Fatal("a second double tap did not open the chart menu again")
	}
	tt.ClickAt(testPoint(b.X+10, b.Y+10))
	tt.Frame()
	if _, ok := menuItem(); ok {
		t.Fatal("pressing outside the chart menu did not close it")
	}

	// A long press raises the crosshair and never opens the menu.
	tt.Advance(400 * time.Millisecond)
	q := testPoint(b.X+a.plotW*0.5, b.Y+cl.plotH*0.6)
	tt.FingerDown(q)
	tt.Frame()
	tt.Advance(500 * time.Millisecond)
	tt.Frame()
	if a.cross.from != cl {
		t.Fatal("long press did not raise the crosshair")
	}
	if _, ok := menuItem(); ok {
		t.Fatal("long press opened the chart menu")
	}
	tt.FingerUp(q)
	tt.Frame()
}

// The Android app draws its first frame before the window has a size. The
// chart still takes the phone layout then: no desktop long-press menu
// that would steal the finger's hold before the crosshair's 0.5s.
func TestPhoneFirstUnsizedFrameStillUsesTouchGestures(t *testing.T) {
	old := androidPlatform
	androidPlatform = true
	defer func() { androidPlatform = old }()
	a := testApp()
	tt := ui.NewTesterWith(a.render, 0, 0, ui.TesterOptions{Dark: true})
	tt.SetTitleBar(ui.TitleBar{Height: tabBarHeight})
	tt.Resize(412, 915)
	for range 3 {
		tt.Frame()
	}
	cl := a.activeCell()
	b := cl.bounds
	p := testPoint(b.X+a.plotW*0.4, b.Y+cl.plotH*0.4)
	tt.FingerDown(p)
	tt.Frame()
	tt.Advance(500 * time.Millisecond)
	tt.Frame()
	if a.cross.from != cl {
		t.Fatal("long press on the first unsized Android frame did not raise the crosshair")
	}
	tt.FingerUp(p)
	tt.Frame()
	if a.cross.from != cl {
		t.Fatal("the crosshair left when the finger lifted")
	}
}

// Android's second tap arrives with Clicks 2 (the OS counts taps for us).
// On touch that is still the chart's own double tap: it opens the menu at
// the tapped point, not the desktop double click's reset or pane toggle.
func TestPhoneDoubleTapWithClicksTwoOpensChartMenu(t *testing.T) {
	a := testApp()
	tt := ui.NewTesterWith(a.render, 412, 915, ui.TesterOptions{Dark: true})
	tt.SetTitleBar(ui.TitleBar{Height: tabBarHeight})
	for range 3 {
		tt.Frame()
	}
	cl := a.activeCell()
	b := cl.bounds
	cl.view.offset = -50
	tt.Frame()
	p := testPoint(b.X+a.plotW*0.4, b.Y+80)
	tt.UsePointer(ui.PointerTouch, 0.5)
	tap := func(clicks int) {
		t.Helper()
		tt.PressButton(p, 0, clicks)
		tt.ReleaseButton(p, 0)
		tt.Frame()
	}
	tap(1)
	tap(2)
	if _, ok := tt.AccessByRole(ui.RoleMenuItem, lang.T("重置图表")); !ok {
		t.Fatal("a touch double tap with Clicks 2 did not open the chart menu")
	}
	if cl.view.offset != -50 {
		t.Fatalf("the touch double tap ran the desktop reset instead of opening the menu: offset %v", cl.view.offset)
	}
}
