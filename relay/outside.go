package main

// What the relay will reach on somebody's behalf. Two doors lead out of the house: the
// signalling socket's ?to=host:port (a bridge to a game server elsewhere) and /fetch (a
// game file from a server's download site). Both refuse every address that is not on the
// public internet, so neither can be turned on the house's own machines, the tailnet or
// the router; and the bridge is only for people the house invited (roadmap #79).

import (
	"crypto/subtle"
	"fmt"
	"net"
	"net/http"
	"syscall"
)

// Ranges that are not the public internet and that net.IP has no method for.
var notPublic = func() []*net.IPNet {
	var nets []*net.IPNet
	for _, cidr := range []string{
		"0.0.0.0/8",                                         // "this network"
		"100.64.0.0/10",                                     // shared address space: carrier NAT, and the tailnet
		"192.0.0.0/24",                                      // IETF protocol assignments
		"192.0.2.0/24", "198.51.100.0/24", "203.0.113.0/24", // documentation
		"198.18.0.0/15", // benchmarking
		"240.0.0.0/4",   // reserved, and the broadcast address
		"64:ff9b:1::/48", "100::/64", "2001:db8::/32",
	} {
		_, n, err := net.ParseCIDR(cidr)
		if err != nil {
			panic(err)
		}
		nets = append(nets, n)
	}
	return nets
}()

// onInternet is whether ip is an address on the public internet.
func onInternet(ip net.IP) bool {
	if ip == nil || ip.IsUnspecified() || ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() ||
		ip.IsLinkLocalMulticast() || ip.IsInterfaceLocalMulticast() || ip.IsMulticast() {
		return false
	}
	for _, n := range notPublic {
		if n.Contains(ip) {
			return false
		}
	}
	return true
}

// publicOnly is a dialer's Control: it runs on the address actually being connected to,
// after any name lookup and on every redirect, so a name that resolves inward (or a site
// that redirects inward) is refused at the socket.
func publicOnly(network, address string, _ syscall.RawConn) error {
	host, _, err := net.SplitHostPort(address)
	if err != nil {
		return err
	}
	if !onInternet(net.ParseIP(host)) {
		return fmt.Errorf("%s is not on the public internet", host)
	}
	return nil
}

// mayGoOutside is whether this request may have the relay bridge it to a server outside
// the house: an invited person, the family login or the admin key. With no keys
// configured (a laptop) the door stands open, as every door here does.
func mayGoOutside(cfg Config, r *http.Request) bool {
	if cfg.AdminKey == "" && cfg.Password == "" {
		return true
	}
	return identify(cfg, r) != nil || familyOrScript(cfg, r)
}

// holdsAdminKey is whether the request carries the admin key itself (as the password of
// basic auth, or as a bearer token): what a script like darkoak's room holds.
func holdsAdminKey(cfg Config, r *http.Request) bool {
	if cfg.AdminKey == "" && cfg.Password == "" {
		return true
	}
	if cfg.AdminKey == "" {
		return false
	}
	if _, password, ok := r.BasicAuth(); ok && constantEqual(password, cfg.AdminKey) {
		return true
	}
	if auth := r.Header.Get("Authorization"); len(auth) > 7 && auth[:7] == "Bearer " && constantEqual(auth[7:], cfg.AdminKey) {
		return true
	}
	return false
}

func constantEqual(a, b string) bool { return subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1 }
