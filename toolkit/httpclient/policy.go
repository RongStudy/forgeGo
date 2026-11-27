package httpclient

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"slices"
	"strconv"
	"strings"
)

var errTarget = errors.New("httpclient: target not allowed")

func validHostname(host string) bool {
	if ip, err := netip.ParseAddr(host); err == nil {
		return ip.Zone() == ""
	}
	host = strings.TrimSuffix(host, ".")
	if host == "" || len(host) > 253 {
		return false
	}
	for label := range strings.SplitSeq(host, ".") {
		if len(label) == 0 || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
			return false
		}
		for _, r := range label {
			if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-') {
				return false
			}
		}
	}
	return true
}

func authority(u *url.URL) (host string, port uint16, ok bool) {
	if u == nil || u.Host == "" {
		return "", 0, false
	}
	host = u.Hostname()
	p := u.Port()
	bare := host
	ip, ipErr := netip.ParseAddr(host)
	if ipErr == nil && ip.Is6() {
		bare = "[" + host + "]"
	}
	if (p == "" && u.Host != bare || p != "" && u.Host != bare+":"+p) || !validHostname(host) {
		return "", 0, false
	}
	if ipErr == nil {
		host = ip.String()
	} else {
		host = strings.ToLower(strings.TrimSuffix(host, "."))
	}
	if p == "" {
		if u.Scheme == "https" {
			return host, 443, true
		}
		return host, 80, true
	}
	v, err := strconv.ParseUint(p, 10, 16)
	return host, uint16(v), err == nil && v != 0 && strconv.FormatUint(v, 10) == p
}

func origin(u *url.URL) string {
	host, port, ok := authority(u)
	if !ok {
		return ""
	}
	if u.Scheme == "https" && port == 443 || u.Scheme == "http" && port == 80 {
		if strings.Contains(host, ":") {
			host = "[" + host + "]"
		}
		return u.Scheme + "://" + host
	}
	return u.Scheme + "://" + net.JoinHostPort(host, strconv.Itoa(int(port)))
}

func validTargetURL(u *url.URL, requireHTTPS bool) bool {
	if u == nil || u.Scheme != "https" && (u.Scheme != "http" || requireHTTPS) || u.User != nil || u.Opaque != "" || u.Fragment != "" || u.RawFragment != "" {
		return false
	}
	if strings.ContainsAny(u.Path, "\\") || strings.IndexFunc(u.Path, control) >= 0 || strings.IndexFunc(u.RawQuery, control) >= 0 {
		return false
	}
	if u.RawPath != "" && u.EscapedPath() != u.RawPath {
		return false
	}
	_, _, ok := authority(u)
	return ok
}

func validateOrigins(origins []string, requireHTTPS bool) error {
	seen := make(map[string]bool, len(origins))
	for _, s := range origins {
		u, err := url.Parse(s)
		if err != nil || !validTargetURL(u, requireHTTPS) || origin(u) != s || seen[s] {
			return errTarget
		}
		seen[s] = true
	}
	return nil
}

func checkTarget(policy TargetPolicy, u *url.URL) error {
	if !validTargetURL(u, policy.RequireHTTPS) {
		return errTarget
	}
	host, port, _ := authority(u)
	if (len(policy.AllowedOrigins) != 0 && !slices.Contains(policy.AllowedOrigins, origin(u))) ||
		(len(policy.AllowedPorts) != 0 && !slices.Contains(policy.AllowedPorts, port)) ||
		(policy.Mode == TargetPublicOnly && len(policy.AllowedPorts) == 0 && port != 443) {
		return errTarget
	}
	if ip, err := netip.ParseAddr(host); err == nil && !allowedIP(policy, ip) {
		return errTarget
	}
	return nil
}

func control(r rune) bool { return r < ' ' || r == 0x7f }

// Exclude special-use, local, translation and documentation ranges. Keep in
// sync with the IANA special-purpose registries; network egress rules still apply.
var specialPublicRanges = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"), netip.MustParsePrefix("100.64.0.0/10"),
	netip.MustParsePrefix("192.0.0.0/24"), netip.MustParsePrefix("192.0.2.0/24"),
	netip.MustParsePrefix("192.88.99.0/24"), netip.MustParsePrefix("198.18.0.0/15"),
	netip.MustParsePrefix("198.51.100.0/24"), netip.MustParsePrefix("203.0.113.0/24"),
	netip.MustParsePrefix("240.0.0.0/4"), netip.MustParsePrefix("2001::/23"),
	netip.MustParsePrefix("2001:db8::/32"), netip.MustParsePrefix("2002::/16"),
	netip.MustParsePrefix("3fff::/20"),
}

var ipv6Global = netip.MustParsePrefix("2000::/3")

func allowedIP(policy TargetPolicy, ip netip.Addr) bool {
	ip = ip.Unmap()
	for _, denied := range policy.DeniedCIDRs {
		if denied.Contains(ip) {
			return false
		}
	}
	if policy.Mode != TargetPublicOnly {
		return true
	}
	if !ip.IsGlobalUnicast() || ip.IsPrivate() || ip.Is6() && !ipv6Global.Contains(ip) {
		return false
	}
	for _, p := range specialPublicRanges {
		if p.Contains(ip) {
			return false
		}
	}
	return true
}

type lookupIPFunc func(context.Context, string, string) ([]netip.Addr, error)

func guardedDial(policy TargetPolicy, lookup lookupIPFunc, dial dialFunc) dialFunc {
	return func(ctx context.Context, network, address string) (net.Conn, error) {
		host, port, err := net.SplitHostPort(address)
		if err != nil {
			return nil, err
		}
		ip, err := netip.ParseAddr(host)
		ips := []netip.Addr{ip}
		if err != nil {
			ips, err = lookup(ctx, "ip", host)
			if err != nil {
				return nil, err
			}
		}
		if len(ips) == 0 {
			return nil, failure("dial", KindPolicy, errTarget)
		}
		for _, ip := range ips {
			if !ip.IsValid() || ip.Zone() != "" || !allowedIP(policy, ip) {
				return nil, failure("dial", KindPolicy, errTarget)
			}
		}
		var last error
		for _, ip := range ips {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			conn, err := dial(ctx, network, net.JoinHostPort(ip.Unmap().String(), port))
			if err == nil {
				return conn, nil
			}
			last = err
		}
		return nil, last
	}
}

func reservedHeader(key string) bool {
	return strings.EqualFold(key, "Idempotency-Key") || strings.EqualFold(key, "X-Idempotency-Key")
}

func token(s string) bool {
	if s == "" {
		return false
	}
	for _, b := range []byte(s) {
		if !(b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z' || b >= '0' && b <= '9' || strings.ContainsRune("!#$%&'*+-.^_`|~", rune(b))) {
			return false
		}
	}
	return true
}

func normalizeHeaders(in http.Header) (http.Header, error) {
	out := make(http.Header, len(in))
	for key, values := range in {
		if reservedHeader(key) {
			return nil, ErrReservedHeader
		}
		if !token(key) {
			return nil, errors.New("invalid header name")
		}
		key = http.CanonicalHeaderKey(key)
		switch key {
		case "Host", "Content-Length", "Connection", "Keep-Alive", "Proxy-Authenticate", "Proxy-Authorization", "Proxy-Connection", "Te", "Trailer", "Transfer-Encoding", "Upgrade":
			return nil, errors.New("unsupported transport-managed header")
		}
		if _, exists := out[key]; exists {
			return nil, errors.New("duplicate header name")
		}
		for _, value := range values {
			if strings.IndexFunc(value, func(r rune) bool { return r != '\t' && control(r) }) >= 0 {
				return nil, errors.New("invalid header value")
			}
		}
		out[key] = slices.Clone(values)
	}
	return out, nil
}

func sensitiveHeader(key string) bool {
	switch strings.ToLower(key) {
	case "authorization", "cookie", "cookie2", "set-cookie", "x-api-key", "api-key", "x-auth-token", "x-signature", "x-signature-time", "referer":
		return true
	}
	return false
}

func publicHeader(key string) bool {
	switch key {
	case "Accept", "Accept-Encoding", "Accept-Language", "Cache-Control", "Content-Type", "Content-Encoding", "If-Modified-Since", "If-None-Match", "User-Agent", "Range", "Last-Event-Id":
		return true
	}
	return false
}

func safeDefaultHeaders(h http.Header, mode TargetMode) bool {
	for key := range h {
		if sensitiveHeader(key) || mode == TargetPublicOnly && !publicHeader(key) {
			return false
		}
	}
	return true
}
