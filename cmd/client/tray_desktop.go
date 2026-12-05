//go:build windows || darwin

package main

import (
	"log"
	"os"

	"github.com/getlantern/systray"
)

func runTray(c *Client) {
	systray.Run(c.onTrayReady, c.onTrayExit)
}

func (c *Client) onTrayReady() {
	systray.SetTitle("f2f")
	systray.SetTooltip("f2f friend-to-friend")
	mOpen := systray.AddMenuItem("Open UI", "Open the local web interface")
	mQuit := systray.AddMenuItem("Quit", "Quit f2f")

	go func() {
		for {
			select {
			case <-mOpen.ClickedCh:
				log.Println("open UI: http://127.0.0.1:8787")
			case <-mQuit.ClickedCh:
				systray.Quit()
				os.Exit(0)
			}
		}
	}()
}

func (c *Client) onTrayExit() {
	log.Println("tray exit")
}
