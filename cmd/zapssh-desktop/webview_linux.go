//go:build linux && desktop

package main

import (
	"errors"
	"fmt"
	"os"

	"github.com/ebitengine/purego"
)

// checkWebView finds out early whether the page can be shown, because Wails
// ends without a word if it cannot.
func checkWebView() error {
	for _, lib := range []string{"libgtk-4.so.1", "libwebkitgtk-6.0.so.4"} {
		if _, err := purego.Dlopen(lib, purego.RTLD_LAZY); err != nil {
			return errors.New("the window needs WebKitGTK 6.0. Install the package libwebkitgtk-6.0-4 (Debian, Ubuntu), webkitgtk6.0 (Fedora) or webkitgtk-6.0 (Arch), or use the command zapssh")
		}
	}
	return nil
}

func complain(err error) { fmt.Fprintln(os.Stderr, "zapssh:", err) }
