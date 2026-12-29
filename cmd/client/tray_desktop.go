//go:build windows || (darwin && cgo)

package main

import (
	"log"
	"os"

	"github.com/getlantern/systray"
)

// runTray shows the notification-area icon until the user quits.
// Windows always builds this file. macOS builds it only with cgo, because
// the menu-bar backend needs Cocoa. Linux, FreeBSD, and a cgo-free macOS
// build keep the daemon without an icon.
func runTray(c *Client) {
	systray.Run(c.onTrayReady, c.onTrayExit)
}

// onTrayReady fills the icon menu. A click on the icon opens that menu;
// "Open UI" is what launches the local page.
func (c *Client) onTrayReady() {
	// Windows receives an icon file built from the PNG. macOS receives the PNG.
	// An empty result is skipped: SetIcon reads the first byte.
	if icon := trayIcon(); len(icon) > 0 {
		systray.SetIcon(icon)
	}
	systray.SetTitle("f2f")
	systray.SetTooltip("f2f friend-to-friend")
	mOpen := systray.AddMenuItem("Open UI", "Open the local web interface")
	mQuit := systray.AddMenuItem("Quit", "Quit f2f")

	go func() {
		for {
			select {
			case <-mOpen.ClickedCh:
				c.openLocalUI()
			case <-mQuit.ClickedCh:
				systray.Quit()
				os.Exit(0)
			}
		}
	}()
}

// onTrayExit records that the notification-area icon has been removed.
func (c *Client) onTrayExit() {
	log.Println("tray exit")
}
