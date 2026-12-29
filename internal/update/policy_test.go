package update

import (
	"net/netip"
	"testing"
)

func TestDefaultPolicyInternetAndLAN(t *testing.T) {
	inet := DefaultPolicy(false)
	if inet.Forge != ForgeGitHub || inet.URL != DefaultGitHubURL || inet.Channel != "" {
		t.Fatalf("internet: %+v", inet)
	}
	lan := DefaultPolicy(true)
	if lan.Forge != ForgeForgejo || lan.URL != "" || lan.Channel != "" {
		t.Fatalf("lan: %+v", lan)
	}
}

func TestNormalizeOmittedChannelStaysFree(t *testing.T) {
	p, err := Normalize(&Config{Source: SourceForge, URL: DefaultGitHubURL}, false)
	if err != nil || p.Channel != "" {
		t.Fatalf("free channel: %+v %v", p, err)
	}
	locked, err := Normalize(&Config{Channel: ChannelUnstable}, false)
	if err != nil || locked.Channel != ChannelUnstable {
		t.Fatalf("locked channel: %+v %v", locked, err)
	}
}

func TestNormalizeServerDefaultsStableAndRejectsDev(t *testing.T) {
	p, err := NormalizeServer(nil, false)
	if err != nil || p.Channel != ChannelStable || p.Forge != ForgeGitHub || p.URL != DefaultGitHubURL {
		t.Fatalf("internet: %+v %v", p, err)
	}
	lan, err := NormalizeServer(nil, true)
	if err != nil || lan.Channel != ChannelStable || lan.Forge != ForgeForgejo || lan.URL != "" {
		t.Fatalf("lan: %+v %v", lan, err)
	}
	if _, err := NormalizeServer(&Config{Channel: ChannelDev}, false); err == nil {
		t.Fatal("dev channel accepted")
	}
	on := true
	kept, err := NormalizeServer(&Config{AutoInstall: &on}, false)
	if err != nil || kept.AutoInstall != nil || kept.Channel != ChannelStable {
		t.Fatalf("auto flags: %+v %v", kept, err)
	}
}

func TestNormalizeCustomRejectsDevAndPublicIP(t *testing.T) {
	_, err := Normalize(&Config{Source: SourceCustom, Channel: ChannelDev, URL: "https://192.168.1.8/f2f"}, false)
	if err == nil {
		t.Fatal("custom dev should fail")
	}
	_, err = Normalize(&Config{Source: SourceCustom, Channel: ChannelStable, URL: "https://8.8.8.8/f2f"}, false)
	if err == nil {
		t.Fatal("public custom IP should fail")
	}
	p, err := Normalize(&Config{Source: SourceCustom, Channel: ChannelStable, URL: "https://192.168.1.8/f2f"}, false)
	if err != nil || p.Source != SourceCustom || p.Forge != "" {
		t.Fatalf("lan custom: %+v %v", p, err)
	}
}

func TestNormalizeImposedInstallNeedsCheck(t *testing.T) {
	on := true
	_, err := Normalize(&Config{AutoInstall: &on}, false)
	if err == nil {
		t.Fatal("install without check should fail")
	}
	p, err := Normalize(&Config{AutoCheck: &on, AutoInstall: &on}, false)
	if err != nil || p.AutoCheck == nil || !*p.AutoCheck || p.AutoInstall == nil || !*p.AutoInstall {
		t.Fatalf("imposed boxes: %+v %v", p, err)
	}
}

func TestHTTPRequiresAllowHTTP(t *testing.T) {
	_, err := Normalize(&Config{URL: "http://github.com/lateo-net/f2f"}, false)
	if err == nil {
		t.Fatal("http without allow_http should fail")
	}
	allow := true
	p, err := Normalize(&Config{Source: SourceCustom, URL: "http://192.168.1.8/f2f", AllowHTTP: &allow}, true)
	if err != nil || !p.AllowHTTP {
		t.Fatalf("lan http: %+v %v", p, err)
	}
}

func TestManifestURLBySource(t *testing.T) {
	forge := DefaultPolicy(false)
	forge.Channel = ChannelStable
	got, err := forge.ManifestURL()
	if err != nil || got != DefaultGitHubURL+"/releases/latest/download/manifest.json" {
		t.Fatalf("stable forge: %q %v", got, err)
	}
	forge.Channel = ChannelUnstable
	got, err = forge.ManifestURL()
	if err != nil || got != DefaultGitHubURL+"/releases/download/unstable/manifest.json" {
		t.Fatalf("unstable forge: %q %v", got, err)
	}
	custom := Policy{Enabled: true, Source: SourceCustom, Channel: ChannelStable, URL: "https://192.168.1.8/f2f"}
	got, err = custom.ManifestURL()
	if err != nil || got != "https://192.168.1.8/f2f/stable/manifest.json" {
		t.Fatalf("custom: %q %v", got, err)
	}
	forgejo := Policy{Enabled: true, Source: SourceForge, Forge: ForgeForgejo, Channel: ChannelStable, URL: "https://git.example/lateo/f2f"}
	got, err = forgejo.ManifestURL()
	if err != nil || got != "https://git.example/lateo/f2f/releases/download/latest/manifest.json" {
		t.Fatalf("stable forgejo: %q %v", got, err)
	}
	forgejo.Channel = ChannelUnstable
	got, err = forgejo.ManifestURL()
	if err != nil || got != "https://git.example/lateo/f2f/releases/download/unstable/manifest.json" {
		t.Fatalf("unstable forgejo: %q %v", got, err)
	}
}

func TestServerOnLANUsesServerAddress(t *testing.T) {
	if !ServerOnLAN("http://192.168.1.8:8080") || !ServerOnLAN("http://localhost:8080") {
		t.Fatal("LAN server address should stay on the LAN")
	}
	if ServerOnLAN("https://www.lateo.net/f2f") {
		t.Fatal("public server address is not LAN")
	}
}

func TestLANAddr(t *testing.T) {
	if !LANAddr(netip.MustParseAddr("192.168.10.20")) || !LANAddr(netip.MustParseAddr("127.0.0.1")) {
		t.Fatal("private and loopback should be LAN")
	}
	if LANAddr(netip.MustParseAddr("8.8.8.8")) {
		t.Fatal("public address is not LAN")
	}
}
