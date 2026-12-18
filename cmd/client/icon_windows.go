//go:build windows

package main

import "f2f"

// trayIcon is the notification-area picture on Windows.
// The systray loads an icon file, so the PNG is packed into one.
func trayIcon() []byte {
	return iconICO(guides.IconPNG())
}
