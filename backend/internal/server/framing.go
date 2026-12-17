package server

import (
	"errors"
	"net"
	"net/http"
	"net/url"
	"strings"
)

func browserParentOrigin(raw string, r *http.Request) (*url.URL, error) {
	if raw == "" {
		scheme := "http"
		if r.TLS != nil {
			scheme = "https"
		}
		raw = scheme + "://" + r.Host
	}
	parsed, err := url.Parse(raw)
	if err != nil || parsed.Host == "" || (parsed.Scheme != "http" && parsed.Scheme != "https") {
		return nil, errors.New("origin must be an http or https origin")
	}
	return &url.URL{Scheme: strings.ToLower(parsed.Scheme), Host: parsed.Host}, nil
}

func mixedContentBlocked(parent, target *url.URL) bool {
	if !strings.EqualFold(parent.Scheme, "https") || !strings.EqualFold(target.Scheme, "http") {
		return false
	}
	host := target.Hostname()
	if strings.EqualFold(host, "localhost") || strings.HasSuffix(strings.ToLower(host), ".localhost") {
		return false
	}
	address := net.ParseIP(host)
	return address == nil || !address.IsLoopback()
}

func frameBlockReason(header http.Header, target, parent *url.URL) string {
	for _, value := range header.Values("X-Frame-Options") {
		for _, part := range strings.Split(value, ",") {
			switch strings.ToUpper(strings.TrimSpace(part)) {
			case "DENY", "ALLOW-FROM":
				return "x_frame_options"
			case "SAMEORIGIN":
				if !sameOrigin(target, parent) {
					return "x_frame_options"
				}
			}
		}
	}
	for _, policy := range header.Values("Content-Security-Policy") {
		for _, directive := range strings.Split(policy, ";") {
			fields := strings.Fields(directive)
			if len(fields) == 0 || !strings.EqualFold(fields[0], "frame-ancestors") {
				continue
			}
			if !frameAncestorsAllow(fields[1:], target, parent) {
				return "frame_ancestors"
			}
		}
	}
	return ""
}

func frameAncestorsAllow(sources []string, target, parent *url.URL) bool {
	if len(sources) == 0 {
		return false
	}
	for _, source := range sources {
		if sourceAllows(source, target, parent) {
			return true
		}
	}
	return false
}

func sourceAllows(source string, target, parent *url.URL) bool {
	source = strings.TrimSpace(source)
	switch source {
	case "", "'none'":
		return false
	case "*":
		return true
	case "'self'":
		return sameOrigin(target, parent)
	}
	if strings.HasPrefix(source, "'") {
		return false
	}

	if strings.HasSuffix(source, ":") && !strings.Contains(source, "/") {
		return schemeMatches(strings.TrimSuffix(source, ":"), parent.Scheme)
	}

	scheme := ""
	rest := source
	if strings.Contains(source, "://") {
		parsed, err := url.Parse(source)
		if err != nil || parsed.Host == "" {
			return false
		}
		scheme = parsed.Scheme
		rest = parsed.Host
	} else if strings.HasPrefix(source, "//") {
		parsed, err := url.Parse("https:" + source)
		if err != nil || parsed.Host == "" {
			return false
		}
		rest = parsed.Host
	}
	hostPattern, portPattern := splitHostPortPattern(rest)
	if hostPattern == "" {
		return false
	}
	if scheme != "" && !schemeMatches(scheme, parent.Scheme) {
		return false
	}
	if !hostMatches(hostPattern, parent.Hostname()) {
		return false
	}
	portScheme := scheme
	if portScheme == "" {
		portScheme = parent.Scheme
	}
	return portMatches(portPattern, portScheme, parent)
}

func splitHostPortPattern(hostPort string) (string, string) {
	if strings.HasPrefix(hostPort, "[") {
		if end := strings.Index(hostPort, "]"); end >= 0 {
			remainder := hostPort[end+1:]
			if strings.HasPrefix(remainder, ":") {
				return hostPort[:end+1], remainder[1:]
			}
			return hostPort[:end+1], ""
		}
	}
	if index := strings.LastIndex(hostPort, ":"); index >= 0 {
		return hostPort[:index], hostPort[index+1:]
	}
	return hostPort, ""
}

func hostMatches(pattern, host string) bool {
	pattern = strings.ToLower(strings.Trim(pattern, "[]"))
	host = strings.ToLower(strings.Trim(host, "[]"))
	if pattern == "*" {
		return host != ""
	}
	if strings.HasPrefix(pattern, "*.") {
		suffix := strings.TrimPrefix(pattern, "*.")
		return host == suffix || strings.HasSuffix(host, "."+suffix)
	}
	return host == pattern
}

func portMatches(pattern, scheme string, parent *url.URL) bool {
	port := effectivePort(parent)
	if pattern == "" {
		return port == defaultPort(scheme)
	}
	if pattern == "*" {
		return true
	}
	return pattern == port
}

func schemeMatches(source, target string) bool {
	source, target = strings.ToLower(source), strings.ToLower(target)
	return source == target || (source == "http" && target == "https")
}

func sameOrigin(a, b *url.URL) bool {
	if !strings.EqualFold(a.Scheme, b.Scheme) || !strings.EqualFold(a.Hostname(), b.Hostname()) {
		return false
	}
	return effectivePort(a) == effectivePort(b)
}

func effectivePort(u *url.URL) string {
	if port := u.Port(); port != "" {
		return port
	}
	return defaultPort(u.Scheme)
}

func defaultPort(scheme string) string {
	switch strings.ToLower(scheme) {
	case "http", "ws":
		return "80"
	case "https", "wss":
		return "443"
	}
	return ""
}
