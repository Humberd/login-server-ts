package gateway

import (
	"context"
	"errors"
	"io"
	"net"
	"net/netip"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/coder/websocket"
)

const (
	// Socket buffers are fixed because the kernel otherwise grows them to several megabytes when one side
	// is slow, memory that counts against the container and hides the slowness from the other side.
	browserSendBuffer    = 64 << 10
	browserReceiveBuffer = 32 << 10
	backendReceiveBuffer = 64 << 10
	backendSendBuffer    = 32 << 10
	downChunk            = 32 << 10
	upChunk              = 8 << 10
)

// ending is why a session stopped. Without a code there is no browser left to tell.
type ending struct {
	reason string
	code   websocket.StatusCode
	text   string
}

var (
	serverEnded     = ending{"server_ended", websocket.StatusNormalClosure, ""}
	serverBroke     = ending{"server_broke", websocket.StatusInternalError, "connection to the game server broke"}
	serverStalled   = ending{"server_stalled", websocket.StatusInternalError, "the game server takes no data"}
	serverDown      = ending{"server_unreachable", websocket.StatusTryAgainLater, "the game server is not reachable"}
	gatewayStops    = ending{"gateway_stops", websocket.StatusGoingAway, "the gateway is shutting down"}
	browserSentText = ending{"browser_sent_text", websocket.StatusUnsupportedData, "only binary frames"}
	browserLeft     = ending{reason: "browser_left"}
	browserTooSlow  = ending{reason: "browser_too_slow"}
	browserIsSilent = ending{reason: "browser_silent"}
	browserVanished = ending{reason: "browser_connection_broke"}
)

type session struct {
	timing  Timing
	metrics *metrics
	browser *websocket.Conn
	socket  *browserSocket
	backend *net.TCPConn

	ended       chan ending
	done        chan struct{}
	browserGone chan struct{}
	seen        atomic.Int64
	// sendingUp is held during each write to the game server, sendingDown during each to the browser.
	sendingUp   chan struct{}
	sendingDown sync.Mutex
	serverReset atomic.Bool

	bytesUp   atomic.Int64
	bytesDown atomic.Int64
}

func newSession(timing Timing, metrics *metrics, socket *browserSocket) *session {
	return &session{timing: timing, metrics: metrics, socket: socket, ended: make(chan ending, 1), done: make(chan struct{}),
		browserGone: make(chan struct{}), sendingUp: make(chan struct{}, 1)}
}

func (s *session) run(stop context.Context, backend string, source netip.AddrPort) (ending, error) {
	if err := s.dial(stop, backend, source); err != nil {
		result := serverDown
		if stop.Err() != nil {
			result = gatewayStops
		} else {
			s.metrics.dialFailures.Add(1)
		}
		_ = s.browser.Close(result.code, result.text)
		return result, err
	}

	s.heard()
	var workers sync.WaitGroup
	workers.Go(func() {
		defer close(s.browserGone)
		s.carryUp()
	})
	workers.Go(s.carryDown)
	workers.Go(s.ping)

	var result ending
	select {
	case result = <-s.ended:
	case <-stop.Done():
		result = gatewayStops
	}

	// The game server learns first that the browser is gone, then the browser gets its farewell. Closing
	// the whole socket at once could throw away the last bytes that the server has not read yet.
	_ = s.backend.CloseWrite()
	_ = s.backend.SetReadDeadline(time.Now().Add(s.timing.BackendLinger))
	s.farewell(stop, result)
	close(s.done)
	workers.Wait()
	if s.socket.lingers.Load() {
		s.socket.finish(stop, s.timing.BrowserWrite)
	}
	_, _ = io.Copy(io.Discard, s.backend)
	_ = s.backend.Close()
	return result, nil
}

func (s *session) farewell(stop context.Context, result ending) {
	if result.code == 0 {
		_ = s.browser.CloseNow()
		return
	}
	if result == serverEnded || result == serverBroke {
		s.socket.lingers.Store(true)
		s.socket.waitForRoom(stop, s.browserGone, s.timing.BrowserWrite)
	}
	_ = s.browser.Close(result.code, result.text)
}

func (s *session) dial(stop context.Context, address string, source netip.AddrPort) error {
	dialer := net.Dialer{Timeout: s.timing.Dial}
	connection, err := dialer.DialContext(stop, "tcp4", address)
	if err != nil {
		return err
	}
	s.backend = connection.(*net.TCPConn)
	_ = s.backend.SetReadBuffer(backendReceiveBuffer)
	_ = s.backend.SetWriteBuffer(backendSendBuffer)
	_ = s.backend.SetWriteDeadline(time.Now().Add(s.timing.Dial))
	destination := s.backend.RemoteAddr().(*net.TCPAddr).AddrPort()
	if _, err = s.backend.Write(proxyHeader(source, destination)); err != nil {
		_ = s.backend.Close()
	}
	return err
}

func (s *session) end(result ending) {
	select {
	case s.ended <- result:
	default:
	}
}

func (s *session) heard() {
	s.seen.Store(time.Now().UnixNano())
}

// carryUp keeps reading after the game server stopped listening: only a reader sees the browser's pongs and its close.
func (s *session) carryUp() {
	buffer := make([]byte, upChunk)
	serverListens := true
	for {
		kind, message, err := s.browser.Reader(context.Background())
		if err != nil {
			s.end(browserEnding(err))
			return
		}
		s.heard()
		if kind != websocket.MessageBinary {
			s.end(browserSentText)
			return
		}
		for {
			n, err := message.Read(buffer)
			if n > 0 {
				s.heard()
				if serverListens {
					serverListens = s.sendUp(buffer[:n])
				}
			}
			if err == io.EOF {
				break
			}
			if err != nil {
				s.end(browserEnding(err))
				return
			}
		}
	}
}

func (s *session) sendUp(data []byte) bool {
	s.sendingUp <- struct{}{}
	_ = s.backend.SetWriteDeadline(time.Now().Add(s.timing.BackendWrite))
	n, err := s.backend.Write(data)
	if errors.Is(err, syscall.ECONNRESET) {
		s.serverReset.Store(true)
	}
	<-s.sendingUp
	s.bytesUp.Add(int64(n))
	s.metrics.bytesUp.Add(int64(n))
	// Any other error means the server hung up. What it sent before that is still being carried down, and
	// the end of that stream says whether it was a normal end, together with serverReset.
	var netError net.Error
	if errors.As(err, &netError) && netError.Timeout() {
		s.end(serverStalled)
	}
	return err == nil
}

func (s *session) carryDown() {
	buffer := make([]byte, downChunk)
	for {
		n, err := s.backend.Read(buffer)
		if n > 0 && !s.sendDown(buffer[:n]) {
			return
		}
		if err == io.EOF {
			if s.wasReset() {
				s.end(serverBroke)
			} else {
				s.end(serverEnded)
			}
			return
		}
		if err != nil {
			s.end(serverBroke)
			return
		}
	}
}

// wasReset: the kernel reports a broken connection only once. When a write got the report, the reader sees what
// looks like a normal end.
func (s *session) wasReset() bool {
	select {
	case s.sendingUp <- struct{}{}:
		<-s.sendingUp
	// Not a reset, that would have ended the write at once.
	case <-time.After(100 * time.Millisecond):
	}
	return s.serverReset.Load()
}

func (s *session) sendDown(data []byte) bool {
	s.sendingDown.Lock()
	defer s.sendingDown.Unlock()
	deadline, cancel := context.WithTimeout(context.Background(), s.timing.BrowserWrite)
	defer cancel()
	err := s.browser.Write(deadline, websocket.MessageBinary, data)
	if err == nil {
		s.bytesDown.Add(int64(len(data)))
		s.metrics.bytesDown.Add(int64(len(data)))
		return true
	}
	// When the connection is closed already, carryUp knows why.
	if deadline.Err() != nil {
		s.end(browserTooSlow)
	} else if !errors.Is(err, net.ErrClosed) {
		s.end(browserLeft)
	}
	return false
}

func (s *session) ping() {
	ticker := time.NewTicker(s.timing.Ping)
	defer ticker.Stop()
	for {
		select {
		case <-s.done:
			return
		case <-ticker.C:
		}
		s.sendPing()
		if time.Since(time.Unix(0, s.seen.Load())) > s.timing.BrowserSilence {
			s.end(browserIsSilent)
			return
		}
	}
}

// sendPing waits for the answer. The library drops the connection when a ping is not taken within 5 s, so a browser
// that is only slow gets none until it has caught up. How long it may stay slow is up to sendDown.
func (s *session) sendPing() {
	if !s.sendingDown.TryLock() {
		return
	}
	release := sync.OnceFunc(s.sendingDown.Unlock)
	defer release()
	if !hasRoom(s.socket.TCPConn) {
		return
	}
	s.socket.written.Store(&release)
	wait, cancel := context.WithTimeout(context.Background(), s.timing.Ping)
	defer cancel()
	_ = s.browser.Ping(wait)
}

func browserEnding(err error) ending {
	switch {
	case websocket.CloseStatus(err) != -1:
		return browserLeft
	// Nobody has closed it on this side yet but a write that ran out of time.
	case errors.Is(err, net.ErrClosed):
		return browserTooSlow
	default:
		return browserVanished
	}
}
