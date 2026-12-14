package main

import (
	"context"
	"embed"
	"flag"
	"os"
	"time"

	"github.com/wailsapp/wails/v2"
	"github.com/wailsapp/wails/v2/pkg/options"
	"github.com/wailsapp/wails/v2/pkg/options/assetserver"
	"github.com/wailsapp/wails/v2/pkg/options/windows"
	"github.com/wailsapp/wails/v2/pkg/runtime"
)

//go:embed all:frontend/dist
var assets embed.FS

func main() {
	cliMode := flag.Bool("cli", false, "以 CLI 模式运行")
	workerMode := flag.Bool("worker", false, "内部 worker 模式")
	workerUID := flag.String("uid", "", "worker 模式：任务 UID")
	flag.Parse()

	if *workerMode && *workerUID != "" {
		os.Exit(runWorker(*workerUID))
		return
	}

	if *cliMode {
		runCLI()
		return
	}

	releaseInstance, alreadyRunning, err := acquireDesktopInstance()
	if err != nil {
		panic(err)
	}
	if alreadyRunning {
		return
	}
	defer releaseInstance()

	app := NewApp()
	firstFrame := make(chan struct{})
	err = wails.Run(&options.App{
		Title:            "Yatori 学习管理工具",
		Width:            1200,
		Height:           780,
		MinWidth:         900,
		MinHeight:        600,
		AssetServer:      &assetserver.Options{Assets: assets},
		BackgroundColour: &options.RGBA{R: 240, G: 242, B: 245, A: 255},
		StartHidden:      true,
		OnStartup: func(ctx context.Context) {
			runtime.EventsOnce(ctx, "desktop:first-frame", func(...interface{}) { close(firstFrame) })
			app.startup(ctx)
		},
		OnDomReady: func(ctx context.Context) {
			// Some hidden WebViews suspend animation frames. Never wait indefinitely.
			select {
			case <-firstFrame:
			case <-time.After(750 * time.Millisecond):
			case <-ctx.Done():
				return
			}
			runtime.WindowShow(ctx)
		},
		OnShutdown: app.shutdown,
		Bind:       []interface{}{app},
		Windows: &windows.Options{
			WebviewIsTransparent: false,
			WindowIsTranslucent:  false,
			DisableWindowIcon:    false,
		},
	})
	if err != nil {
		panic(err)
	}
}
