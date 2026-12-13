//go:build windows

package renderer

import "github.com/wailsapp/wails/v3/pkg/w32"

// offscreenWindowExStyle keeps the offscreen renderer window out of the taskbar and Alt+Tab
// switcher and prevents it from stealing focus from the active desktop window.
func offscreenWindowExStyle() int {
	return int(w32.WS_EX_TOOLWINDOW | w32.WS_EX_NOACTIVATE)
}
