package main

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// The palette of the earlier web interface.
var (
	colInk      = s.Hex("#243b45")
	colMuted    = s.Hex("#607681")
	colLine     = s.Hex("#dce5e8")
	colField    = s.Hex("#c7d6dc")
	colPrimary  = s.Hex("#1b6575")
	colDark     = s.Hex("#144b58")
	colPressed  = s.Hex("#0f3d48")
	colWindow   = s.Hex("#f4f7f8")
	colSide     = s.Hex("#f8fbfc")
	colEditor   = s.Hex("#fbfcfd")
	colTint     = s.Hex("#e9f1f4")
	colTintLine = s.Hex("#d3e2e7")
	colSelected = s.Hex("#edf5f7")
	colOK       = s.Hex("#377357")
	colPending  = s.Hex("#965e12")
	colError    = s.Hex("#a22533")
	colCovered  = s.Hex("#8a9ba3")
	colWarnBg   = s.Hex("#fff7ea")
	colWarnText = s.Hex("#8a4b00")
	colWarnLine = s.Hex("#e0aa50")
	colOrigBg   = s.Hex("#fff1dc")
	colOrigLine = s.Hex("#f0d2a4")
	colGoodBg   = s.Hex("#f0f7f5")
	colGoodText = s.Hex("#356353")
	colExport   = s.Hex("#243b45")
)

// theme is the light theme in the brand's teal.
func theme() *ui.Theme {
	t := *ui.LightTheme()
	t.Accent = colPrimary
	t.AccentHover = colDark
	t.AccentPressed = colPressed
	t.AccentText = s.Hex("#ffffff")
	t.Text = colInk
	t.TextMuted = colMuted
	t.Border = colField
	t.Background = s.Hex("#ffffff")
	t.Surface = s.Hex("#ffffff")
	t.SurfaceHover = s.Hex("#f3f7f8")
	t.SurfacePressed = s.Hex("#e7eff2")
	t.Focus = s.Hex("#8db7f3")
	t.Selection = colPrimary.Alpha(0.16)
	t.Radius = 6
	t.FontSize = 13
	return &t
}

var (
	fill    = s.Of(s.Width(s.Fill), s.Height(s.Fill))
	grow    = s.Of(s.Grow(1), s.MinWidth(0))
	muted   = s.Of(s.TextColor(colMuted))
	small   = s.Of(s.FontSize(12), s.LineHeight(1.65))
	tiny    = s.Of(s.FontSize(11), s.LineHeight(1.7))
	strong  = s.FontWeight(s.Semibold)
	mono    = s.Font("Consolas")
	okText  = s.TextColor(colOK)
	errText = s.TextColor(colError)

	primaryLook = s.Of(
		s.Background(colPrimary), s.TextColor(s.Hex("#ffffff")), s.BorderColor(colPrimary),
		s.Hover(s.Background(colDark)), s.Pressed(s.Background(colPressed)),
	)
	secondaryLook = s.Of(s.Background(s.Hex("#ffffff")), s.BorderWidth(1), s.BorderColor(colField), s.TextColor(s.Hex("#314e59")))
	textButton    = s.Of(
		s.Background(s.Transparent), s.BorderWidth(0), s.Padding(4, 0), s.TextColor(colPrimary), s.FontWeight(s.Semibold),
		s.Hover(s.Background(s.Transparent), s.Underline(true)), s.Pressed(s.Background(s.Transparent)),
	)
	exportLook = s.Of(s.Background(colExport), s.TextColor(s.Hex("#ffffff")), s.Hover(s.Background(s.Hex("#1a2d35"))))
	buttonSize = s.Of(s.Padding(9, 15), s.FontWeight(s.Semibold))

	hint     = s.Of(s.FontSize(11), s.LineHeight(1.8), s.TextColor(colMuted))
	warnHint = s.Of(s.FontSize(11), s.LineHeight(1.8), s.TextColor(colWarnText), s.Background(colWarnBg),
		s.BorderWidth(0, 0, 0, 3), s.BorderColor(colWarnLine), s.Padding(8, 10))
	originalTag = s.Of(s.FontSize(10), s.FontWeight(s.Semibold), s.Padding(0, 5), s.Radius(3),
		s.Background(colOrigBg), s.TextColor(colWarnText), s.BorderWidth(1), s.BorderColor(colOrigLine))

	selectTrigger = s.Of(
		s.Direction(s.Horizontal), s.Align(s.Center), s.Gap(8), s.Padding(8, 10), s.Radius(6),
		s.BorderWidth(1), s.BorderColor(colField), s.Background(s.Hex("#ffffff")), s.MinWidth(140),
		s.Hover(s.Background(s.Hex("#f6f9fa"))),
	)
	menuPanel = s.Of(
		s.Padding(4), s.Radius(8), s.MinWidth(220), s.MaxHeight(420), s.Overflow(s.Scroll),
		s.Background(s.Hex("#ffffff")), s.BorderWidth(1), s.BorderColor(colLine),
		s.Shadow(s.BoxShadow{Y: 6, Blur: 20, Color: s.RGBA(0, 0, 0, 0.16)}),
	)
	menuOption = s.Of(
		s.Direction(s.Horizontal), s.Align(s.Center), s.Gap(8), s.Padding(5, 8), s.MinHeight(26), s.Radius(5),
		s.Focused(s.Background(colPrimary), s.TextColor(s.Hex("#ffffff"))),
	)
	menuGroup = s.Of(s.FontSize(11), s.TextColor(colMuted), s.Padding(8, 8, 2, 8))
)

// button makes a button of a look, which more attributes may change.
func button[V ui.StringValue](label V, look ...s.Attr) ui.Element {
	return ui.Button(label).Style(buttonSize).Style(look...)
}

func hintText[V ui.StringValue](text V) ui.Element {
	return ui.Text(text).Style(hint)
}
