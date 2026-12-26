package gateway

import (
	"bytes"
	"context"
	"net"
	"net/http"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// fullSocket is a session whose browser has read nothing until the kernel took no more, and how much it took.
func fullSocket(t *testing.T) (*session, *websocket.Conn, int) {
	t.Helper()
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	require.NoError(t, err)
	sessions := make(chan *session, 1)
	server := &http.Server{
		ReadHeaderTimeout: time.Second,
		ConnContext: func(ctx context.Context, connection net.Conn) context.Context {
			return context.WithValue(ctx, socketKey{}, connection)
		},
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			s := newSession(DefaultTiming(), newMetrics(), r.Context().Value(socketKey{}).(*browserSocket))
			var err error
			s.browser, err = accept(w, r, s.heard)
			assert.NoError(t, err)
			sessions <- s
		}),
	}
	go func() { _ = server.Serve(browserListener{listener}) }()
	t.Cleanup(func() { _ = server.Close() })

	transport := receiving(256 << 10)
	t.Cleanup(transport.CloseIdleConnections)
	browser, _, err := websocket.Dial(context.Background(), "ws://"+listener.Addr().String(),
		&websocket.DialOptions{HTTPClient: &http.Client{Transport: transport}})
	require.NoError(t, err)
	t.Cleanup(func() { _ = browser.CloseNow() })
	browser.SetReadLimit(-1)

	s := <-sessions
	t.Cleanup(func() { _ = s.socket.TCPConn.Close() })
	// 1024 bytes with the header, so that a full buffer ends between two frames.
	const payload = 1020
	frame := append([]byte{0x82, 126, payload >> 8, payload & 0xff}, bytes.Repeat([]byte{7}, payload)...)
	size := 0
	// A refused write waits until a third of the buffer is free, while a new one takes any room at once. Only
	// repeated new ones leave none.
	for refused := 0; refused < 15; {
		require.NoError(t, s.socket.SetWriteDeadline(time.Now().Add(100*time.Millisecond)))
		n, err := s.socket.TCPConn.Write(frame)
		if err != nil {
			require.Zero(t, n, "half a frame would spoil the stream")
			refused++
			continue
		}
		refused = 0
		size += payload
	}
	require.False(t, hasRoom(s.socket.TCPConn))
	require.NoError(t, s.socket.SetWriteDeadline(time.Time{}))
	return s, browser, size
}

func TestPingSparesABrowserThatHasNoRoom(t *testing.T) {
	s, browser, size := fullSocket(t)
	started := time.Now()
	s.sendPing()
	assert.Less(t, time.Since(started), time.Second)
	assert.True(t, s.sendingDown.TryLock(), "free for the next write")
	s.sendingDown.Unlock()

	go func() { _ = s.browser.Close(websocket.StatusNormalClosure, "") }()
	got, err := readAll(t, browser)
	assert.Equal(t, websocket.StatusNormalClosure, websocket.CloseStatus(err), "%v", err)
	assert.Equal(t, size, len(got))
}

func TestFarewellWaitsForABrowserThatHasNoRoom(t *testing.T) {
	s, browser, size := fullSocket(t)
	left := make(chan struct{})
	go func() {
		s.farewell(context.Background(), serverEnded)
		close(left)
	}()
	// Longer than the 5 s that the library waits.
	time.Sleep(6 * time.Second)
	got, err := readAll(t, browser)
	assert.Equal(t, websocket.StatusNormalClosure, websocket.CloseStatus(err), "%v", err)
	assert.Equal(t, size, len(got))
	<-left
}

func TestFarewellEndsWhenTheGatewayStops(t *testing.T) {
	s, _, _ := fullSocket(t)
	stop, cancel := context.WithCancel(context.Background())
	cancel()
	started := time.Now()
	s.farewell(stop, serverEnded)
	s.socket.finish(stop, time.Minute)
	assert.Less(t, time.Since(started), 7*time.Second)
}
