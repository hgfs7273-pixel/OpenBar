package main

import (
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
}
