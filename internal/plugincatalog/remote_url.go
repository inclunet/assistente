package plugincatalog

import (
	"errors"
	"net/netip"
	"net/url"
	"strconv"
	"strings"

	"golang.org/x/net/idna"
)

// AddressHost normalizes the representation of a validated HTTPS authority.
// The transfer retains an explicit default port for network consent.
func AddressHost(u *url.URL, omitDefault bool) string {
	name := u.Hostname()
	if addr, err := netip.ParseAddr(u.Hostname()); err == nil && addr.Is6() {
		name = "[" + addr.String() + "]"
	} else if !isASCIIHost(name) {
		ascii, err := idna.Lookup.ToASCII(name)
		if err != nil {
			return ""
		}
		name = ascii
	} else {
		name = strings.ToLower(name)
	}
	port := u.Port()
	if port == "" {
		return name
	}
	number := strings.TrimLeft(port, "0")
	if omitDefault && number == "443" {
		return name
	}
	return name + ":" + number
}

func isASCIIHost(host string) bool {
	return strings.IndexFunc(host, func(r rune) bool { return r > 127 }) < 0
}

// RemoteURL validates a marketplace or package Git HTTPS address.
func RemoteURL(raw string) (*url.URL, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.Opaque != "" || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" {
		return nil, errors.New("PLUGIN_REPOSITORY_URL")
	}
	if AddressHost(u, true) == "" {
		return nil, errors.New("PLUGIN_REPOSITORY_URL")
	}
	if u.Path == "" {
		u.Path = "/"
	}
	if port := u.Port(); port != "" {
		n, err := strconv.ParseUint(port, 10, 16)
		if err != nil || n == 0 {
			return nil, errors.New("PLUGIN_REPOSITORY_URL")
		}
	} else if strings.HasSuffix(u.Host, ":") {
		return nil, errors.New("PLUGIN_REPOSITORY_URL")
	}
	return u, nil
}

// GitURL removes trailing protocol separators while retaining escaped path bytes.
func GitURL(raw string) (*url.URL, error) {
	u, err := RemoteURL(raw)
	if err != nil {
		return nil, err
	}
	escaped := strings.TrimRight(u.EscapedPath(), "/")
	u.Path, err = url.PathUnescape(escaped)
	u.RawPath = ""
	if u.EscapedPath() != escaped {
		u.RawPath = escaped
	}
	return u, err
}
