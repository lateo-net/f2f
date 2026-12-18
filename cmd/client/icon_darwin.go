//go:build darwin

package main

import "f2f"

// trayIcon is the menu-bar picture on macOS.
// The systray accepts a PNG, scaled down from docs/f2f_alt.png.
func trayIcon() []byte {
	return iconPNGSize(guides.IconPNG(), 128)
}
