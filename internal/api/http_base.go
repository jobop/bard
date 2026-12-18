package api

import (
	"errors"
	"net"
	"net/url"
	"regexp"
	"strconv"
	"strings"
)

var gatewayPath = regexp.MustCompile(`^(/[A-Za-z0-9._~-]+)*$`)

// ValidGatewayPath accepts a canonical routing prefix, never an API query.
func ValidGatewayPath(prefix string) bool {
	if !gatewayPath.MatchString(prefix) {
		return false
	}
	for _, segment := range strings.Split(prefix, "/") {
		if segment == "." || segment == ".." {
			return false
		}
	}
	return true
}

// HTTPBase normalizes the default port and a single optional trailing slash.
// Keep the scheme and gateway prefix when advertising a Store.
func HTTPBase(raw string) (*url.URL, error) {
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" ||
		strings.Contains(u.Host, "%") || strings.HasSuffix(u.Host, ":") ||
		raw != u.Scheme+"://"+u.Host+u.Path || !ValidGatewayPath(strings.TrimSuffix(u.Path, "/")) {
		return nil, errors.New("expected HTTP(S) base URL with an optional gateway path")
	}
	port := u.Port()
	if port == "" {
		port = "80"
		if u.Scheme == "https" {
			port = "443"
		}
	}
	number, err := strconv.ParseUint(port, 10, 16)
	if err != nil || number == 0 {
		return nil, errors.New("invalid HTTP port")
	}
	u.Host = net.JoinHostPort(strings.ToLower(u.Hostname()), strconv.Itoa(int(number)))
	u.Path = strings.TrimSuffix(u.Path, "/")
	return u, nil
}
