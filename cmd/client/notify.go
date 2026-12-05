package main

import (
	"fmt"
	"os/exec"
	"runtime"
	"strings"
)

// notify sends a best-effort desktop notification.
// Failures (missing tool, security policy) are silently ignored.
func (c *Client) notify(title, body string) {
	defer func() { recover() }() // never panic

	switch runtime.GOOS {
	case "linux", "freebsd":
		// notify-send works on Linux and on FreeBSD (libnotify / xfce4-notifyd)
		if path, err := exec.LookPath("notify-send"); err == nil {
			cmd := exec.Command(path, "-a", "f2f", title, body)
			cmd.Stdout = nil
			cmd.Stderr = nil
			_ = cmd.Run()
		}
	case "windows":
		script := fmt.Sprintf(`
try {
  [Windows.UI.Notifications.ToastNotificationManager, Windows.UI.Notifications, ContentType = WindowsRuntime] | Out-Null
  $template = [Windows.UI.Notifications.ToastNotificationManager]::GetTemplateContent([Windows.UI.Notifications.ToastTemplateType]::ToastText02)
  $text = $template.GetElementsByTagName("text")
  $text.Item(0).AppendChild($template.CreateTextNode("%s")) | Out-Null
  $text.Item(1).AppendChild($template.CreateTextNode("%s")) | Out-Null
  $toast = [Windows.UI.Notifications.ToastNotification]::new($template)
  [Windows.UI.Notifications.ToastNotificationManager]::CreateToastNotifier("f2f").Show($toast)
} catch {}
`, escapePS(title), escapePS(body))
		cmd := exec.Command("powershell", "-NoProfile", "-NonInteractive", "-Command", script)
		cmd.Stdout = nil
		cmd.Stderr = nil
		_ = cmd.Run()
	}
	// always silent — no log, no error returned to caller
}

func escapePS(s string) string {
	return strings.ReplaceAll(s, `"`, `'`)
}
