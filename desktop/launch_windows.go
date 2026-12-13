package main

import (
	"log"
	"path/filepath"
	"runtime"
	"unsafe"

	"github.com/jchv/go-webview2"
	"github.com/jchv/go-webview2/webviewloader"
	"golang.org/x/sys/windows"
)

var getDpiForSystem = windows.NewLazySystemDLL("user32.dll").NewProc("GetDpiForSystem")

var systemParametersInfo = windows.NewLazySystemDLL("user32.dll").NewProc("SystemParametersInfoW")

// launcherSize is the launcher's size in physical pixels at scale (the
// screen's DPI), kept within the screen's free area (all but the taskbar).
func launcherSize(scale uint) (width, height uint) {
	width, height = launcherWidth*scale/96, launcherHeight*scale/96
	var area struct{ Left, Top, Right, Bottom int32 }
	const spiGetWorkArea = 0x30
	if ok, _, _ := systemParametersInfo.Call(spiGetWorkArea, 0, uintptr(unsafe.Pointer(&area)), 0); ok != 0 {
		width = min(width, uint(area.Right-area.Left)*94/100)
		height = min(height, uint(area.Bottom-area.Top)*94/100)
	}
	return width, height
}

// webViewOpener opens the launcher in WebView2, or is nil when this Windows
// has no WebView2 runtime (then the app works as before, player window only).
func webViewOpener(dataDir string) windowOpener {
	if _, err := webviewloader.GetInstalledVersion(); err != nil {
		log.Print("no WebView2: ", err)
		return nil
	}
	return func(html string, h launcherHandlers) launcherWindow {
		closed := make(chan struct{})
		ready := make(chan webview2.WebView)
		go func() {
			// A Win32 window belongs to the thread that made it, and so does its
			// message loop; WebView2 also wants that thread in a COM apartment.
			runtime.LockOSThread()
			defer close(closed)
			windows.CoInitializeEx(0, windows.COINIT_APARTMENTTHREADED)
			defer windows.CoUninitialize()
			// The window size is in physical pixels: scale it for 150 %, 200 % screens.
			scale := uint(96)
			if dpi, _, _ := getDpiForSystem.Call(); dpi != 0 {
				scale = uint(dpi)
			}
			width, height := launcherSize(scale)
			w := webview2.NewWithOptions(webview2.WebViewOptions{
				DataPath:  filepath.Join(dataDir, "webview2"),
				AutoFocus: true,
				WindowOptions: webview2.WindowOptions{
					Title: "Swarm", Width: width, Height: height, IconId: 1, Center: true,
				},
			})
			ready <- w
			if w == nil {
				return
			}
			// A binding is there in every page the web view shows, and a file
			// or link dropped on the window navigates it: only the launcher
			// page knows the token its calls must carry (launch.go: call).
			token := newBridgeToken()
			w.Bind("_cpCall", func(t, fn, arg string) (string, error) { return h.call(token, t, fn, arg) })
			w.SetHtml(tokenBridge(html, "_cpCall", token))
			w.Run()
		}()
		w := <-ready
		if w == nil {
			log.Print("the launcher window could not be made")
			return launcherWindow{close: func() {}, closed: closed, failed: true}
		}
		return launcherWindow{
			close:  func() { w.Dispatch(w.Destroy) },
			closed: closed,
		}
	}
}
