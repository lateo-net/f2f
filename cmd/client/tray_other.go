//go:build !windows && !darwin

package main

import "log"

func runTray(c *Client) {
	log.Println("tray not available on this platform, running as daemon")
	select {}
}

func (c *Client) onTrayReady() {}
func (c *Client) onTrayExit()  {}
