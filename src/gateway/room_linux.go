package gateway

import (
	"net"

	"golang.org/x/sys/unix"
)

// hasRoom tells whether the kernel takes a small write to connection at once. A closed connection has room.
func hasRoom(connection *net.TCPConn) bool {
	raw, err := connection.SyscallConn()
	if err != nil {
		return true
	}
	room := true
	_ = raw.Control(func(descriptor uintptr) {
		polled := []unix.PollFd{{Fd: int32(descriptor), Events: unix.POLLOUT}}
		_, err := unix.Poll(polled, 0)
		// Go's own scheduler signals its threads often enough to interrupt this.
		for err == unix.EINTR {
			_, err = unix.Poll(polled, 0)
		}
		room = err != nil || polled[0].Revents != 0
	})
	return room
}
