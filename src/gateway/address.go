package gateway

import (
	"net/http"
	"net/netip"
	"strings"
)

// clientAddress is the player's address. X-Forwarded-For counts only when a trusted proxy sent the request,
// and then only up to the first hop, seen from here, that is not a trusted proxy itself.
func clientAddress(request *http.Request, trusted []netip.Prefix) netip.Addr {
	peer, err := netip.ParseAddrPort(request.RemoteAddr)
	if err != nil {
		return netip.Addr{}
	}
	address := peer.Addr().Unmap().WithZone("")
	hops := strings.Split(strings.Join(request.Header.Values("X-Forwarded-For"), ","), ",")
	for i := len(hops) - 1; i >= 0 && isTrusted(address, trusted); i-- {
		hop, err := netip.ParseAddr(strings.TrimSpace(hops[i]))
		if err != nil {
			break
		}
		address = hop.Unmap().WithZone("")
	}
	return address
}

func isTrusted(address netip.Addr, trusted []netip.Prefix) bool {
	for _, prefix := range trusted {
		if prefix.Contains(address) {
			return true
		}
	}
	return false
}

// playable: the game server keeps addresses as IPv4 and reads 0 as "disconnected".
func playable(address netip.Addr) bool {
	return address.Is4() && !address.IsUnspecified() && !address.IsMulticast()
}
