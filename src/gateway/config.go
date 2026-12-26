// Package gateway carries the game's TCP byte stream over a WebSocket, for the client that runs in a browser.
package gateway

import (
	"errors"
	"fmt"
	"net"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const (
	EnvListen           = "GATEWAY_LISTEN"
	EnvInternalListen   = "GATEWAY_INTERNAL_LISTEN"
	EnvBackend          = "GATEWAY_BACKEND"
	EnvAllowedOrigins   = "GATEWAY_ALLOWED_ORIGINS"
	EnvTrustedProxies   = "GATEWAY_TRUSTED_PROXIES"
	EnvMaxOpen          = "GATEWAY_MAX_OPEN"
	EnvMaxOpenPerIP     = "GATEWAY_MAX_OPEN_PER_IP"
	EnvMaxNewPerMinute  = "GATEWAY_MAX_NEW_PER_MINUTE_PER_IP"
	defaultListen       = ":8080"
	defaultInternal     = ":9090"
	defaultMaxOpen      = 500
	defaultMaxOpenPerIP = 8
	defaultMaxNewPerIP  = 30
)

type Config struct {
	Listen         string
	InternalListen string
	Backend        string
	AllowedOrigins []string
	TrustedProxies []netip.Prefix
	Limits         Limits
	Timing         Timing
}

type Limits struct {
	Open              int
	OpenPerIP         int
	NewPerMinutePerIP int
}

type Timing struct {
	Dial         time.Duration
	BrowserWrite time.Duration
	BackendWrite time.Duration
	Ping         time.Duration
	// BrowserSilence is how long a browser may answer no ping and send nothing.
	BrowserSilence time.Duration
	// BackendLinger is how long the game server gets to read the last bytes of a browser that left.
	BackendLinger time.Duration
}

func DefaultTiming() Timing {
	return Timing{
		Dial:           5 * time.Second,
		BrowserWrite:   20 * time.Second,
		BackendWrite:   20 * time.Second,
		Ping:           20 * time.Second,
		BrowserSilence: 50 * time.Second,
		BackendLinger:  2 * time.Second,
	}
}

func ConfigFromEnv(getenv func(string) string) (Config, error) {
	var problems []error
	number := func(key string, fallback int) int {
		value := strings.TrimSpace(getenv(key))
		if value == "" {
			return fallback
		}
		parsed, err := strconv.Atoi(value)
		if err != nil || parsed < 1 {
			problems = append(problems, fmt.Errorf("%s must be a whole number above 0, got %q", key, value))
			return fallback
		}
		return parsed
	}

	config := Config{
		Listen:         text(getenv(EnvListen), defaultListen),
		InternalListen: text(getenv(EnvInternalListen), defaultInternal),
		Backend:        text(getenv(EnvBackend), ""),
		Limits: Limits{
			Open:              number(EnvMaxOpen, defaultMaxOpen),
			OpenPerIP:         number(EnvMaxOpenPerIP, defaultMaxOpenPerIP),
			NewPerMinutePerIP: number(EnvMaxNewPerMinute, defaultMaxNewPerIP),
		},
		Timing: DefaultTiming(),
	}

	host, port, err := net.SplitHostPort(config.Backend)
	if number, portErr := strconv.ParseUint(port, 10, 16); err != nil || portErr != nil || host == "" || number == 0 {
		problems = append(problems, fmt.Errorf("%s must be host:port of the game server, got %q", EnvBackend, config.Backend))
	}

	for _, entry := range list(getenv(EnvAllowedOrigins)) {
		origin, err := normalizeOrigin(entry)
		if err != nil {
			problems = append(problems, fmt.Errorf("%s: %w", EnvAllowedOrigins, err))
			continue
		}
		config.AllowedOrigins = append(config.AllowedOrigins, origin)
	}
	if len(config.AllowedOrigins) == 0 {
		problems = append(problems, fmt.Errorf("%s names no website, so nobody could connect", EnvAllowedOrigins))
	}

	for _, entry := range list(getenv(EnvTrustedProxies)) {
		prefix, err := parsePrefix(entry)
		if err != nil {
			problems = append(problems, fmt.Errorf("%s: %w", EnvTrustedProxies, err))
			continue
		}
		config.TrustedProxies = append(config.TrustedProxies, prefix)
	}

	return config, errors.Join(problems...)
}

func text(value, fallback string) string {
	if value = strings.TrimSpace(value); value != "" {
		return value
	}
	return fallback
}

func list(value string) []string {
	var entries []string
	for _, entry := range strings.Split(value, ",") {
		if entry = strings.TrimSpace(entry); entry != "" {
			entries = append(entries, entry)
		}
	}
	return entries
}

func normalizeOrigin(value string) (string, error) {
	parsed, err := url.Parse(strings.ToLower(value))
	if err != nil || parsed.Host == "" || (parsed.Scheme != "http" && parsed.Scheme != "https") ||
		strings.Trim(parsed.Path, "/") != "" || parsed.RawQuery != "" || parsed.Fragment != "" || parsed.User != nil {
		return "", fmt.Errorf("%q is not an origin such as https://example.com", value)
	}
	host := parsed.Host
	// A browser leaves the default port out of the Origin header.
	if defaultPort := map[string]string{"http": ":80", "https": ":443"}[parsed.Scheme]; strings.HasSuffix(host, defaultPort) {
		host = strings.TrimSuffix(host, defaultPort)
	}
	return parsed.Scheme + "://" + host, nil
}

func parsePrefix(value string) (netip.Prefix, error) {
	if address, err := netip.ParseAddr(value); err == nil {
		address = address.Unmap()
		return netip.PrefixFrom(address, address.BitLen()), nil
	}
	prefix, err := netip.ParsePrefix(value)
	if err != nil {
		return netip.Prefix{}, fmt.Errorf("%q is neither an address nor a range such as 172.16.0.0/12", value)
	}
	if prefix.Bits() == 0 {
		return netip.Prefix{}, fmt.Errorf("%q trusts everybody, so anyone could choose the address they are seen with", value)
	}
	return prefix.Masked(), nil
}
