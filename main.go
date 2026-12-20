package main

import (
	"log"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

// The window's preferred and least sizes, in DIPs.
const (
	prefWidth, prefHeight = 1280, 860
	minWidth, minHeight   = 980, 680
)

func main() {
	sys := &desktop{}
	m := newModel(&App{}, sys)
	mygo.App.WhenReady(func() {
		w, h := fitWindow(mygo.Screen.PrimaryDisplay().WorkArea)
		sys.win = mygo.NewWindow(mygo.WindowOptions{
			Title: "替明 · Excel 测试数据生成器",
			Width: w, Height: h,
			MinWidth: min(minWidth, w), MinHeight: min(minHeight, h),
			Content: ui.View(m.view),
		})
	})
	if err := mygo.App.Run(); err != nil {
		log.Fatal(err)
	}
}

// fitWindow keeps the window inside the screen's work area, with a margin,
// so its title bar is never above the screen: a 4K screen at 250% leaves
// about 1536x816 DIPs, less than the preferred size.
func fitWindow(work mygo.Rectangle) (w, h int) {
	const margin = 24
	w, h = prefWidth, prefHeight
	if work.Width > 0 {
		w = min(w, work.Width-2*margin)
	}
	if work.Height > 0 {
		h = min(h, work.Height-2*margin)
	}
	return max(w, 640), max(h, 480)
}
