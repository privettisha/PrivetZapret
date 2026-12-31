package main

import (
	"fmt"
	"image/png"
	"os"
	"path/filepath"
	"testing"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/test"
	"fyne.io/fyne/v2/widget"
)

func TestWindowsDiscordDialog(t *testing.T) {
	a := test.NewApp()
	defer a.Quit()
	a.Settings().SetTheme(newPrivetTheme())
	w := test.NewWindow(widget.NewLabel(""))
	defer w.Close()
	w.Resize(fyne.NewSize(840, 600))
	w.Show()
	for _, direct := range []bool{false, true} {
		voiceText := "Подключить голос напрямую"
		if direct {
			voiceText = "Вернуть голос через PrivetZapret"
		}
		for _, button := range []string{voiceText, "Подобрать профиль чата", "Закрыть"} {
			chat, voice := false, false
			showDiscordOptions(w, direct, func() { chat = true }, func() { voice = true })
			overlay := w.Canvas().Overlays().Top()
			if overlay == nil {
				t.Fatal("missing Discord options")
			}
			if dir := os.Getenv("PRIVETZAPRET_PREVIEW"); dir != "" && button == voiceText {
				f, err := os.Create(filepath.Join(dir, fmt.Sprintf("discord-%t.png", direct)))
				if err != nil {
					t.Fatal(err)
				}
				err = png.Encode(f, w.Canvas().Capture())
				f.Close()
				if err != nil {
					t.Fatal(err)
				}
			}
			for _, o := range test.LaidOutObjects(overlay) {
				if b, ok := o.(*widget.Button); ok && b.Text == button {
					test.Tap(b)
					break
				}
			}
			if w.Canvas().Overlays().Top() != nil || chat != (button == "Подобрать профиль чата") || voice != (button == voiceText) {
				t.Fatalf("wrong action for %q", button)
			}
		}
	}
}
