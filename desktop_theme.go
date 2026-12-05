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

func desktopHeader() fyne.CanvasObject {
	title := canvas.NewText("PrivetZapret", color.NRGBA{0x12, 0x25, 0x44, 0xff})
	title.TextSize = 28
	title.TextStyle.Bold = true
	site := widget.NewButtonWithIcon("privetdns.ru", theme.NavigateNextIcon(), func() { platformOpenBrowser("https://privetdns.ru/") })
	site.Importance = widget.LowImportance
	return container.NewVBox(container.NewPadded(container.NewHBox(title, layout.NewSpacer(), site)), widget.NewSeparator())
}

func desktopSection(title string, items ...fyne.CanvasObject) fyne.CanvasObject {
	content := container.NewVBox(widget.NewLabelWithStyle(title, fyne.TextAlignLeading, fyne.TextStyle{Bold: true}))
	content.Add(container.NewVBox(items...))
	background := canvas.NewRectangle(color.White)
	background.CornerRadius = 12
	return container.NewStack(background, container.NewPadded(content))
}
