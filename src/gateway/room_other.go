//go:build !linux

package gateway

import "net"

// The gateway runs on Linux; elsewhere it only has to build for development.
func hasRoom(*net.TCPConn) bool { return true }
