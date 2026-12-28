package phone

import (
	"errors"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
)

// Address reads what a person typed as the address of a server's page. An
// address with no scheme gets https. http is for a server on a private
// network only, because anyone between the phone and the server can read and
// change it.
func Address(typed string) (string, error) {
	typed = strings.TrimSpace(typed)
	if typed == "" {
		return "", errors.New("Type the server's address first.")
	}
	if !strings.Contains(typed, "://") {
		typed = "https://" + typed
	}
	u, err := url.Parse(typed)
	if err != nil || u.Hostname() == "" || strings.ContainsAny(u.Host, " \\") {
		return "", errors.New("That is not an address. One looks like https://gooey.example/status/.")
	}
	if u.User != nil {
		return "", errors.New("Leave the name and password out of the address. The server's page asks for them.")
	}
	u.Scheme = strings.ToLower(u.Scheme)
	if u.Host, err = authority(u); err != nil {
		return "", err
	}
	switch {
	case u.Scheme == "https":
	case u.Scheme == "http" && private(u.Hostname()):
	case u.Scheme == "http":
		return "", errors.New("A server outside your own network needs https, so that nobody else can read or change its pages.")
	default:
		return "", errors.New("A server's address starts with https://.")
	}
	if u.Path == "" {
		u.Path = "/"
	}
	return u.String(), nil
}

// authority is u's host and port as a browser writes them. The app compares
// it with the addresses that its web view asks for (Rules.java).
func authority(u *url.URL) (string, error) {
	host := strings.TrimSuffix(strings.ToLower(u.Hostname()), ".")
	if ip, err := netip.ParseAddr(host); err == nil {
		if ip.Zone() != "" {
			return "", errors.New("An address with a % in it does not open in a page.")
		}
		ip = ip.Unmap()
		host = ip.String()
		if ip.Is6() {
			host = "[" + host + "]"
		}
	} else if last := host[strings.LastIndexByte(host, '.')+1:]; numeric(last) {
		// A browser reads such a host as an IP address, and not as this one.
		return "", errors.New("Write an IP address as four numbers with dots, such as 192.168.1.20.")
	}
	if u.Port() == "" {
		return host, nil
	}
	port, err := strconv.ParseUint(u.Port(), 10, 16)
	if err != nil {
		return "", errors.New("A port is a number up to 65535.")
	}
	if port != map[string]uint64{"http": 80, "https": 443}[u.Scheme] {
		host += ":" + strconv.FormatUint(port, 10)
	}
	return host, nil
}

// numeric says that a browser reads a host that ends in the label s as an IP
// address (the URL standard's "ends in a number").
func numeric(s string) bool {
	hex, isHex := strings.CutPrefix(s, "0x")
	if isHex {
		return strings.Trim(hex, "0123456789abcdef") == ""
	}
	return s != "" && strings.Trim(s, "0123456789") == ""
}

// shared is the range that carriers and some VPNs use for addresses that
// are not on the internet (RFC 6598).
var shared = netip.MustParsePrefix("100.64.0.0/10")

// private says that host is on the person's own network, by its address or
// by a name that the public DNS does not have.
func private(host string) bool {
	if ip, err := netip.ParseAddr(host); err == nil {
		return ip.IsPrivate() || ip.IsLoopback() || ip.IsLinkLocalUnicast() || shared.Contains(ip.Unmap())
	}
	host = strings.TrimSuffix(strings.ToLower(host), ".")
	if !strings.Contains(host, ".") {
		return true
	}
	for _, end := range []string{".local", ".internal", ".lan", ".home.arpa", ".localhost"} {
		if strings.HasSuffix(host, end) {
			return true
		}
	}
	return false
}

// nameOf is what a server is called when the person gave it no name.
func nameOf(address string) string {
	u, err := url.Parse(address)
	if err != nil {
		return address
	}
	return u.Host + strings.TrimSuffix(u.Path, "/")
}
