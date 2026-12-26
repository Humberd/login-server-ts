package gateway

import (
	"context"
	"io"
	"net"
	"sync/atomic"
	"time"
)

// browserSocket is the connection below a WebSocket.
type browserSocket struct {
	*net.TCPConn
	lingers atomic.Bool
	// written is called once, after the next write.
	written atomic.Pointer[func()]
}

type browserListener struct {
	net.Listener
}

func (l browserListener) Accept() (net.Conn, error) {
	connection, err := l.Listener.Accept()
	if err != nil {
		return nil, err
	}
	socket := connection.(*net.TCPConn)
	_ = socket.SetWriteBuffer(browserSendBuffer)
	_ = socket.SetReadBuffer(browserReceiveBuffer)
	return &browserSocket{TCPConn: socket}, nil
}

func (s *browserSocket) Write(data []byte) (int, error) {
	n, err := s.TCPConn.Write(data)
	if written := s.written.Swap(nil); written != nil {
		(*written)()
	}
	return n, err
}

// Close ends only the sending side once the socket lingers. The WebSocket library closes 5 s after its farewell,
// and what a stalled browser still sends to a closed socket resets the connection, with all it has not read yet.
func (s *browserSocket) Close() error {
	if !s.lingers.Load() {
		return s.TCPConn.Close()
	}
	_ = s.CloseWrite()
	return s.SetReadDeadline(time.Now())
}

// finish closes a lingering socket when the browser has closed its side, when patience ends or at stop.
func (s *browserSocket) finish(stop context.Context, patience time.Duration) {
	_ = s.SetReadDeadline(time.Now().Add(patience))
	release := context.AfterFunc(stop, func() { _ = s.TCPConn.Close() })
	defer release()
	_, _ = io.Copy(io.Discard, s.TCPConn)
	_ = s.TCPConn.Close()
}

// waitForRoom returns when a small write no longer has to wait for a slow browser.
func (s *browserSocket) waitForRoom(stop context.Context, gone <-chan struct{}, patience time.Duration) {
	giveUp := time.NewTimer(patience)
	defer giveUp.Stop()
	poll := time.NewTicker(20 * time.Millisecond)
	defer poll.Stop()
	for !hasRoom(s.TCPConn) {
		select {
		case <-stop.Done():
			return
		case <-gone:
			return
		case <-giveUp.C:
			return
		case <-poll.C:
		}
	}
}
