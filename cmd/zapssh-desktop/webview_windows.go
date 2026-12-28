package main

import (
	"errors"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

// checkWebView finds out early whether the page can be shown. Windows 11 and
// current Windows 10 include WebView2, but it can be missing. Where to look:
// https://learn.microsoft.com/microsoft-edge/webview2/concepts/distribution
func checkWebView() error {
	const client = `Microsoft\EdgeUpdate\Clients\{F3017226-FE2A-4295-8BDF-00C3A9A7E4C5}`
	for _, place := range []struct {
		root registry.Key
		path string
	}{
		{registry.LOCAL_MACHINE, `SOFTWARE\WOW6432Node\` + client},
		{registry.LOCAL_MACHINE, `SOFTWARE\` + client},
		{registry.CURRENT_USER, `Software\` + client},
	} {
		k, err := registry.OpenKey(place.root, place.path, registry.QUERY_VALUE)
		if err != nil {
			continue
		}
		version, _, err := k.GetStringValue("pv")
		k.Close()
		if err == nil && version != "" && version != "0.0.0.0" {
			return nil
		}
	}
	return errors.New("the window needs Microsoft Edge WebView2, which is missing on this computer. Install the WebView2 Runtime from https://developer.microsoft.com/microsoft-edge/webview2/ and start zapssh again")
}

// complain shows an error. A Windows program with a window has no terminal.
func complain(err error) {
	text, _ := windows.UTF16PtrFromString(err.Error())
	title, _ := windows.UTF16PtrFromString("zapssh cannot start")
	_, _ = windows.MessageBox(0, text, title, windows.MB_OK|windows.MB_ICONERROR)
}
