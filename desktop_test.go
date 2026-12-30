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

func TestDesktopSections(t *testing.T) {
	a := test.NewApp()
	defer a.Quit()
	status := statusSettings(Status{Installed: true, Active: true, ServiceRunning: true, Platform: "Windows · amd64", DNSSupported: true, TelegramReady: true, InstalledVersion: appVersion, Mode: "balanced", YoutubeProfile: "standard", Services: defaultServices()}, Config{Services: defaultServices(), Mode: "balanced", YoutubeProfile: "standard", TelegramRoute: "media", CustomDomains: []string{"example.org"}})
	w := desktopWindow(a, status, false)
	defer w.Close()
	w.Show()
	locate := func(text string) *widget.Button {
		for _, o := range test.LaidOutObjects(w.Content()) {
			if b, ok := o.(*widget.Button); ok && b.Text == text {
				return b
			}
		}
		t.Fatalf("no button %q", text)
		return nil
	}
	for _, size := range []fyne.Size{fyne.NewSize(1010, 735), fyne.NewSize(840, 600)} {
		w.Resize(size)
		for i, section := range []string{"Подключение", "Сервисы", "Домены", "DNS", "WARP", "Диагностика", "Обновления", "Настройки"} {
			test.Tap(locate(section))
			if section == "Подключение" {
				for _, obj := range test.LaidOutObjects(w.Content()) {
					if b, ok := obj.(*widget.Button); ok && (b.Text == "Открыть YouTube через WARP" || b.Text == "Открыть окно YouTube") {
						t.Fatal("keep WARP controls on their own tab")
					}
				}
			}
			if locate(section).Importance != widget.HighImportance {
				t.Fatal("wrong selection", section)
			}
			if min := w.Content().MinSize(); min.Width > size.Width || min.Height > size.Height {
				t.Errorf("%s requires %v at %v", section, min, size)
			}
			if dir := os.Getenv("PRIVETZAPRET_PREVIEW"); dir != "" {
				path := filepath.Join(dir, fmt.Sprintf("page-%d-%d.png", int(size.Width), i))
				f, err := os.Create(path)
				if err != nil {
					t.Fatal(err)
				}
				err = png.Encode(f, w.Canvas().Capture())
				f.Close()
				if err != nil {
					t.Fatal(err)
				}
			}
		}
	}
}
