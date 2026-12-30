package main

import (
	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/layout"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"
	"image/color"
)

// Colors follow privetdns.ru; retain Fyne's accessible font and keyboard focus.
type privetTheme struct{ fyne.Theme }

func newPrivetTheme() fyne.Theme { return &privetTheme{theme.LightTheme()} }
func (t *privetTheme) Color(name fyne.ThemeColorName, variant fyne.ThemeVariant) color.Color {
	switch name {
	case theme.ColorNameSuccess:
		return color.NRGBA{0x0d, 0x77, 0x54, 0xff}
	case theme.ColorNameWarning:
		return color.NRGBA{0x93, 0x51, 0x0d, 0xff}
	case theme.ColorNamePlaceHolder:
		return muted
	case theme.ColorNameDisabled:
		return color.NRGBA{0x7a, 0x89, 0xa0, 0xff}
	case theme.ColorNamePrimary, theme.ColorNameHyperlink:
		return color.NRGBA{0x24, 0x55, 0xd6, 0xff}
	case theme.ColorNameBackground:
		return color.NRGBA{0xf4, 0xf7, 0xfc, 0xff}
	case theme.ColorNameForeground:
		return color.NRGBA{0x12, 0x25, 0x44, 0xff}
	case theme.ColorNameInputBackground, theme.ColorNameOverlayBackground:
		return color.White
	case theme.ColorNameButton:
		return color.NRGBA{0xe8, 0xf0, 0xff, 0xff}
	case theme.ColorNameInputBorder, theme.ColorNameSeparator:
		return color.NRGBA{0xdb, 0xe5, 0xf5, 0xff}
	case theme.ColorNameFocus:
		return color.NRGBA{0x24, 0x55, 0xd6, 0x45}
	}
	return t.Theme.Color(name, theme.VariantLight)
}
func (t *privetTheme) Size(name fyne.ThemeSizeName) float32 {
	switch name {
	case theme.SizeNamePadding:
		return 6
	case theme.SizeNameInnerPadding:
		return 8
	case theme.SizeNameInputRadius, theme.SizeNameSelectionRadius:
		return 8
	case theme.SizeNameText:
		return 14
	case theme.SizeNameHeadingText:
		return 26
	}
	return t.Theme.Size(name)
}

var (
	ink    = color.NRGBA{0x14, 0x26, 0x44, 0xff}
	muted  = color.NRGBA{0x50, 0x63, 0x7d, 0xff}
	accent = color.NRGBA{0x24, 0x55, 0xd6, 0xff}
)

func caption(s string) *widget.Label {
	l := widget.NewLabel(s)
	l.Wrapping = fyne.TextWrapWord
	l.Importance = widget.LowImportance
	return l
}
func typeLine(s string, size float32, c color.Color, bold bool) *canvas.Text {
	t := canvas.NewText(s, c)
	t.TextStyle.Bold = bold
	t.TextSize = size
	return t
}
func inset(vertical, horizontal float32, content fyne.CanvasObject) *fyne.Container {
	return container.New(layout.NewCustomPaddedLayout(vertical, vertical, horizontal, horizontal), content)
}
func surface(content fyne.CanvasObject) fyne.CanvasObject {
	bg := canvas.NewRectangle(color.White)
	bg.CornerRadius = 14
	bg.StrokeColor = color.NRGBA{0xdf, 0xe6, 0xf2, 0xff}
	bg.StrokeWidth = 1
	return container.NewStack(bg, inset(14, 16, content))
}
func desktopSection(title string, items ...fyne.CanvasObject) fyne.CanvasObject {
	body := container.NewVBox(inset(2, 6, typeLine(title, 17, ink, true)))
	for _, item := range items {
		body.Add(item)
	}
	return surface(body)
}

type desktopPage struct {
	title string
	icon  fyne.Resource
	body  fyne.CanvasObject
}

func desktopShell(w fyne.Window, status *widget.Label, activity *widget.ProgressBarInfinite, pages ...desktopPage) fyne.CanvasObject {
	logo := canvas.NewImageFromResource(fyne.NewStaticResource("icon.svg", iconSVG))
	logo.FillMode = canvas.ImageFillContain
	logo.SetMinSize(fyne.NewSize(35, 35))
	brand := container.NewHBox(logo, container.NewVBox(typeLine("PrivetZapret", 17, ink, true), typeLine("v"+appVersion, 12, muted, false)))
	heading := typeLine(pages[0].title, 26, ink, true)
	view := container.NewStack()
	buttons := make([]*widget.Button, len(pages))
	choose := func(idx int) {
		for i, b := range buttons {
			b.Importance = widget.LowImportance
			if i == idx {
				b.Importance = widget.HighImportance
			}
			b.Refresh()
		}
		heading.Text = pages[idx].title
		heading.Refresh()
		view.Objects = []fyne.CanvasObject{pages[idx].body}
		view.Refresh()
	}
	nav := container.NewVBox(inset(11, 5, brand), inset(5, 0, widget.NewSeparator()))
	for i, p := range pages {
		b := widget.NewButtonWithIcon(p.title, p.icon, func() { choose(i) })
		b.Alignment = widget.ButtonAlignLeading
		buttons[i] = b
		if i == 5 {
			nav.Add(inset(7, 3, widget.NewSeparator()))
		}
		nav.Add(b)
	}
	choose(0)
	site := widget.NewButtonWithIcon("privetdns.ru", theme.NavigateNextIcon(), func() { platformOpenBrowser("https://privetdns.ru/") })
	site.IconPlacement = widget.ButtonIconTrailingText
	site.Importance = widget.LowImportance
	side := container.NewStack(canvas.NewRectangle(color.White), inset(13, 13, container.NewBorder(nav, site, nil, nil)))
	title := container.NewBorder(nil, nil, heading, nil, status)
	status.Alignment = fyne.TextAlignTrailing
	status.Truncation = fyne.TextTruncateEllipsis
	top := container.NewVBox(inset(7, 2, title), activity)
	w.SetPadded(false)
	return container.NewBorder(nil, nil, container.NewHBox(side, widget.NewSeparator()), nil, inset(16, 18, container.NewBorder(top, nil, nil, nil, view)))
}
