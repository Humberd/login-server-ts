package gateway

import (
	"encoding/binary"
	"net/netip"
)

const (
	proxySignature    = "\r\n\r\n\x00\r\nQUIT\n"
	proxyV2Command    = 0x21
	proxyTCPOverIPv4  = 0x11
	proxyIPv4Length   = 12
	proxyHeaderLength = 16 + proxyIPv4Length
)

// proxyHeader is the PROXY protocol v2 header that tells the game server whom it talks to.
// https://www.haproxy.org/download/2.9/doc/proxy-protocol.txt, section 2.2
func proxyHeader(source, destination netip.AddrPort) []byte {
	header := make([]byte, 0, proxyHeaderLength)
	header = append(header, proxySignature...)
	header = append(header, proxyV2Command, proxyTCPOverIPv4)
	header = binary.BigEndian.AppendUint16(header, proxyIPv4Length)
	sourceIP, destinationIP := source.Addr().Unmap().As4(), destination.Addr().Unmap().As4()
	header = append(header, sourceIP[:]...)
	header = append(header, destinationIP[:]...)
	header = binary.BigEndian.AppendUint16(header, source.Port())
	return binary.BigEndian.AppendUint16(header, destination.Port())
}
