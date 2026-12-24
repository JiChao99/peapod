package main

import (
	_ "embed"
	"log"
	"os"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/plugins/updater"
	updaternative "github.com/egoist/mygo/plugins/updater/native"
	"github.com/egoist/mygo/ui"
)

const appVersion = "0.20.1"

// iconSmallPNG is a simplified bold rendition of the logo for small sizes
// (taskbar, tray, panel mark). Fine detail (pod ring, dots, leaf) does not
// survive 16-32px, so small sizes use three chunky windows with the first
// highlighted. The full-detail assets/icon.png feeds the exe resource and
// the README.
//
//go:embed assets/icon-small.png
var iconSmallPNG []byte

func main() {
	if len(os.Args) > 1 {
		prepareCLIOutput()
	}
	if code, handled := runCLI(os.Args[1:], os.Stdin, os.Stdout, os.Stderr); handled {
		os.Exit(code)
	}
	a := newApp()
	if err := a.loadSettings(); err != nil {
		log.Printf("load settings: %v", err)
		a.settingsErr = a.tr("err.settingsRead") + ": " + err.Error()
	}
	mygo.App.SetLanguages("en", "zh-Hans", "zh-Hant", "ja")
	mygo.App.SetLocale(mygoLocale(a.lang))
	// The panel is native UI; only guest pages call Go, through Sync.
	mygo.BindAs("Sync", &SyncService{a})
	mygo.Use(updaternative.New(updater.Options{DisableAutomaticChecks: true}))

	mygo.App.WhenReady(func() {
		updater.OnChange(a.syncAutomaticChecksPreference)
		updater.SetAutomaticChecks(a.defaults.AutoUpdate)
		a.win = mygo.NewWindow(mygo.WindowOptions{
			Title:          "Peapod",
			Width:          1440,
			Height:         900,
			MinWidth:       1000,
			MinHeight:      640,
			StateKey:       "main2",
			TitleBarStyle:  mygo.TitleBarHidden,
			TitleBarHeight: titleBarHeight,
			Content:        ui.View(a.view),
		})
		if err := mygo.App.Dock.SetIcon(iconSmallPNG); err != nil {
			log.Printf("set app icon: %v", err)
		}
		if err := a.startMCP(); err != nil {
			log.Printf("start mcp: %v", err)
		}
		a.win.Invalidate()
	})

	if err := mygo.App.Run(); err != nil {
		log.Fatal(err)
	}
}
