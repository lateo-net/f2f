package update

import (
	"net"
	"net/netip"
	"net/url"
	"strings"
)

// LANAddr reports a private, unique-local, link-local, loopback, or
// directly connected address. Custom update sources may use only these.
func LANAddr(ip netip.Addr) bool {
	ip = ip.Unmap().WithZone("")
	if !ip.IsValid() || ip.IsUnspecified() || ip.IsMulticast() {
		return false
	}
	if ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() {
		return true
	}
	return onLocalSubnet(ip)
}

// onLocalSubnet reports whether ip belongs to a prefix assigned to this host.
func onLocalSubnet(ip netip.Addr) bool {
	ifaces, err := net.InterfaceAddrs()
	if err != nil {
		return false
	}
	for _, candidate := range ifaces {
		network, ok := candidate.(*net.IPNet)
		if !ok || network == nil {
			continue
		}
		prefix, err := netip.ParsePrefix(network.String())
		if err != nil {
			continue
		}
		if prefix.Contains(ip) {
			return true
		}
	}
	return false
}

// ServerOnLAN reports whether the community server address is on the LAN.
// A public server address means the client can reach the Internet.
func ServerOnLAN(raw string) bool {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Hostname() == "" {
		return false
	}
	host := u.Hostname()
	if strings.EqualFold(host, "localhost") {
		return true
	}
	return HostLAN(host) == nil
}

// HostLAN resolves host and requires every answer to be a LAN address.
func HostLAN(host string) error {
	if ip, err := netip.ParseAddr(host); err == nil {
		if !LANAddr(ip) {
			return errPublicCustom
		}
		return nil
	}
	addrs, err := net.LookupIP(host)
	if err != nil || len(addrs) == 0 {
		return errResolveCustom
	}
	for _, raw := range addrs {
		addr, ok := netip.AddrFromSlice(raw)
		if !ok || !LANAddr(addr) {
			return errPublicCustom
		}
	}
	return nil
}
