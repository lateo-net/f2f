//go:build (!windows && !darwin) || (darwin && !cgo)

package main

import "log"

// runTray keeps the client alive without a notification-area icon.
func runTray(c *Client) {
	log.Println("tray not available on this platform, running as daemon")
	select {}
}

// onTrayReady is unused when the platform has no tray icon.
func (c *Client) onTrayReady() {}

// onTrayExit is unused when the platform has no tray icon.
func (c *Client) onTrayExit() {}
