package gateway

import (
	"net/http"
	"net/netip"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestClientAddress(t *testing.T) {
	trusted := []netip.Prefix{netip.MustParsePrefix("10.0.0.0/8"), netip.MustParsePrefix("fd00::/8")}
	tests := []struct {
		name      string
		peer      string
		forwarded []string
		want      string
	}{
		{"no proxy", "203.0.113.9:5000", nil, "203.0.113.9"},
		{"a stranger cannot name an address", "203.0.113.9:5000", []string{"198.51.100.1"}, "203.0.113.9"},
		{"one proxy", "10.0.0.2:5000", []string{"198.51.100.1"}, "198.51.100.1"},
		{"IPv6 proxy", "[fd00::2]:5000", []string{"198.51.100.1"}, "198.51.100.1"},
		{"mapped addresses", "[::ffff:10.0.0.2]:5000", []string{"::ffff:198.51.100.1"}, "198.51.100.1"},
		{"what the player sent before the proxy's entry does not count", "10.0.0.2:5000", []string{"1.1.1.1, 198.51.100.1"}, "198.51.100.1"},
		{"the same over two headers", "10.0.0.2:5000", []string{"1.1.1.1", "198.51.100.1"}, "198.51.100.1"},
		{"two proxies", "10.0.0.2:5000", []string{"1.1.1.1, 198.51.100.1, 10.0.0.3"}, "198.51.100.1"},
		{"garbage stops the search", "10.0.0.2:5000", []string{"198.51.100.1, nonsense, 10.0.0.3"}, "10.0.0.3"},
		{"proxy without the header", "10.0.0.2:5000", nil, "10.0.0.2"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			request := &http.Request{RemoteAddr: test.peer, Header: http.Header{"X-Forwarded-For": test.forwarded}}
			assert.Equal(t, test.want, clientAddress(request, trusted).String())
		})
	}
}

func TestPlayable(t *testing.T) {
	assert.True(t, playable(netip.MustParseAddr("203.0.113.9")))
	for _, address := range []string{"0.0.0.0", "224.0.0.1", "2001:db8::1"} {
		assert.False(t, playable(netip.MustParseAddr(address)), address)
	}
	assert.False(t, playable(netip.Addr{}))
}

func TestProxyHeader(t *testing.T) {
	header := proxyHeader(netip.MustParseAddrPort("203.0.113.9:51234"), netip.MustParseAddrPort("172.30.0.2:7180"))
	assert.Equal(t, []byte{
		0x0d, 0x0a, 0x0d, 0x0a, 0x00, 0x0d, 0x0a, 0x51, 0x55, 0x49, 0x54, 0x0a,
		0x21, 0x11, 0, 12,
		203, 0, 113, 9,
		172, 30, 0, 2,
		0xc8, 0x22,
		0x1c, 0x0c,
	}, header)
}
