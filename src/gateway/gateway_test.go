package gateway

import (
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"io"
	"log/slog"
	"math/rand/v2"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	testOrigin = "https://play.example.com"
	patience   = 10 * time.Second
)

type safeBuffer struct {
	mu   sync.Mutex
	data bytes.Buffer
}

func (b *safeBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.data.Write(p)
}

func (b *safeBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.data.String()
}

type harness struct {
	t        *testing.T
	gateway  *Gateway
	log      *safeBuffer
	url      string
	internal string
	stop     func()
}

func start(t *testing.T, backend string, change func(*Config)) *harness {
	t.Helper()
	before := runtime.NumGoroutine()

	config := Config{
		Backend:        backend,
		AllowedOrigins: []string{testOrigin},
		TrustedProxies: []netip.Prefix{netip.MustParsePrefix("127.0.0.0/8")},
		Limits:         Limits{Open: 100, OpenPerIP: 50, NewPerMinutePerIP: 1000},
		Timing:         DefaultTiming(),
	}
	if change != nil {
		change(&config)
	}
	log := &safeBuffer{}
	g := New(config, slog.New(slog.NewTextHandler(log, nil)))

	public, err := net.Listen("tcp4", "127.0.0.1:0")
	require.NoError(t, err)
	internal, err := net.Listen("tcp4", "127.0.0.1:0")
	require.NoError(t, err)
	ctx, cancel := context.WithCancel(context.Background())
	served := make(chan error, 1)
	go func() { served <- g.serve(ctx, public, internal) }()

	h := &harness{t: t, gateway: g, log: log, url: "ws://" + public.Addr().String() + Path, internal: "http://" + internal.Addr().String()}
	h.stop = sync.OnceFunc(func() {
		cancel()
		select {
		case err := <-served:
			assert.NoError(t, err)
		case <-time.After(15 * time.Second):
			t.Error("the gateway does not stop")
		}
	})
	t.Cleanup(func() {
		h.stop()
		http.DefaultClient.CloseIdleConnections()
		noLeaks(t, before)
	})
	return h
}

func noLeaks(t *testing.T, before int) {
	deadline := time.Now().Add(patience)
	for runtime.NumGoroutine() > before {
		if time.Now().After(deadline) {
			stacks := make([]byte, 1<<20)
			t.Errorf("%d goroutines before, %d after:\n%s", before, runtime.NumGoroutine(), stacks[:runtime.Stack(stacks, true)])
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func (h *harness) dial(change func(*websocket.DialOptions)) (*websocket.Conn, *http.Response, error) {
	options := &websocket.DialOptions{
		HTTPHeader:   http.Header{"Origin": {testOrigin}, "X-Forwarded-For": {"203.0.113.9"}},
		Subprotocols: []string{Subprotocol},
	}
	if change != nil {
		change(options)
	}
	ctx, cancel := context.WithTimeout(context.Background(), patience)
	defer cancel()
	browser, response, err := websocket.Dial(ctx, h.url, options)
	if err == nil {
		browser.SetReadLimit(-1)
		h.t.Cleanup(func() { _ = browser.CloseNow() })
	}
	return browser, response, err
}

func (h *harness) connect() *websocket.Conn {
	h.t.Helper()
	browser, _, err := h.dial(nil)
	require.NoError(h.t, err)
	return browser
}

func from(address string) func(*websocket.DialOptions) {
	return func(options *websocket.DialOptions) { options.HTTPHeader.Set("X-Forwarded-For", address) }
}

func (h *harness) eventually(check func() bool, message string) {
	h.t.Helper()
	require.Eventually(h.t, check, patience, 5*time.Millisecond, message)
}

func (h *harness) metric(line string) func() bool {
	return func() bool {
		var text bytes.Buffer
		h.gateway.metrics.writeTo(&text)
		return strings.Contains(text.String(), line+"\n")
	}
}

// readAll returns everything the browser got and how the connection ended.
func readAll(t *testing.T, browser *websocket.Conn) ([]byte, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	var received []byte
	for {
		kind, data, err := browser.Read(ctx)
		if err != nil {
			return received, err
		}
		assert.Equal(t, websocket.MessageBinary, kind)
		received = append(received, data...)
	}
}

func closeError(t *testing.T, browser *websocket.Conn) websocket.CloseError {
	t.Helper()
	_, err := readAll(t, browser)
	var closed websocket.CloseError
	require.ErrorAs(t, err, &closed)
	return closed
}

type player struct {
	*net.TCPConn
	header []byte
}

// gameServer reads the PROXY header of each connection and hands the rest to handle.
func gameServer(t *testing.T, handle func(player)) string {
	t.Helper()
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	require.NoError(t, err)
	var handlers sync.WaitGroup
	handlers.Go(func() {
		for {
			connection, err := listener.Accept()
			if err != nil {
				return
			}
			handlers.Go(func() {
				defer func() { _ = connection.Close() }()
				header := make([]byte, proxyHeaderLength)
				_ = connection.SetDeadline(time.Now().Add(30 * time.Second))
				if _, err := io.ReadFull(connection, header); err != nil {
					t.Errorf("no header: %v", err)
					return
				}
				handle(player{connection.(*net.TCPConn), header})
			})
		}
	})
	t.Cleanup(func() {
		_ = listener.Close()
		handlers.Wait()
	})
	return listener.Addr().String()
}

func echo(p player) { _, _ = io.Copy(p, p) }

func exchange(t *testing.T, browser *websocket.Conn, message string) string {
	t.Helper()
	require.NoError(t, browser.Write(context.Background(), websocket.MessageBinary, []byte(message)))
	_, data, err := browser.Read(context.Background())
	require.NoError(t, err)
	return string(data)
}

func noise(seed uint64, size int) []byte {
	source := rand.New(rand.NewPCG(seed, 1))
	data := make([]byte, size)
	for i := range data {
		data[i] = byte(source.Uint32())
	}
	return data
}

func inChunks(source *rand.Rand, data []byte, largest int, send func([]byte) error) error {
	for len(data) > 0 {
		size := min(1+source.IntN(largest), len(data))
		if err := send(data[:size]); err != nil {
			return err
		}
		data = data[size:]
	}
	return nil
}

func TestStreamIsByteExactInBothDirections(t *testing.T) {
	const size = 3 << 20
	toServer, toBrowser := noise(1, size), noise(2, size)
	received := make(chan []byte, 1)
	h := start(t, gameServer(t, func(p player) {
		var directions sync.WaitGroup
		directions.Go(func() {
			got := make([]byte, size)
			_, err := io.ReadFull(p, got)
			assert.NoError(t, err)
			received <- got
		})
		directions.Go(func() {
			assert.NoError(t, inChunks(rand.New(rand.NewPCG(3, 1)), toBrowser, 70_000, func(chunk []byte) error {
				_, err := p.Write(chunk)
				return err
			}))
		})
		directions.Wait()
	}), nil)

	browser := h.connect()
	assert.Equal(t, Subprotocol, browser.Subprotocol())
	var sending sync.WaitGroup
	sending.Go(func() {
		source := rand.New(rand.NewPCG(4, 1))
		assert.NoError(t, inChunks(source, toServer, 100_000, func(chunk []byte) error {
			if source.IntN(3) > 0 {
				return browser.Write(context.Background(), websocket.MessageBinary, chunk)
			}
			message, err := browser.Writer(context.Background(), websocket.MessageBinary)
			if err != nil {
				return err
			}
			if err := inChunks(source, chunk, 5_000, func(part []byte) error { _, err := message.Write(part); return err }); err != nil {
				return err
			}
			return message.Close()
		}))
	})
	got, err := readAll(t, browser)
	sending.Wait()

	assert.Equal(t, websocket.StatusNormalClosure, websocket.CloseStatus(err))
	assert.True(t, bytes.Equal(toBrowser, got), "bytes to the browser differ, got %d", len(got))
	assert.True(t, bytes.Equal(toServer, <-received), "bytes to the game server differ")
	h.eventually(h.metric(`game_gateway_bytes_total{direction="to_server"} 3145728`), "counted")
	h.eventually(h.metric(`game_gateway_bytes_total{direction="to_browser"} 3145728`), "counted")
}

func TestHeaderComesBeforeGameBytes(t *testing.T) {
	first := make(chan player, 1)
	h := start(t, gameServer(t, func(p player) {
		hello := make([]byte, 5)
		_, _ = io.ReadFull(p, hello)
		assert.Equal(t, "hello", string(hello))
		first <- p
	}), nil)

	browser := h.connect()
	require.NoError(t, browser.Write(context.Background(), websocket.MessageBinary, []byte("hello")))
	header := (<-first).header
	assert.Equal(t, proxySignature, string(header[:12]))
	assert.Equal(t, []byte{0x21, 0x11, 0, 12, 203, 0, 113, 9, 127, 0, 0, 1}, header[12:24])
	assert.NotZero(t, binary.BigEndian.Uint16(header[24:26]))
	assert.Equal(t, netip.MustParseAddrPort(h.gateway.config.Backend).Port(), binary.BigEndian.Uint16(header[26:28]))
}

func TestServerMaySpeakFirst(t *testing.T) {
	h := start(t, gameServer(t, func(p player) {
		_, _ = p.Write([]byte("challenge"))
		echo(p)
	}), nil)
	browser := h.connect()
	_, data, err := browser.Read(context.Background())
	require.NoError(t, err)
	assert.Equal(t, "challenge", string(data))
}

func TestForwardedAddressFromAStrangerIsIgnored(t *testing.T) {
	header := make(chan []byte, 1)
	h := start(t, gameServer(t, func(p player) { header <- p.header }), func(config *Config) {
		config.TrustedProxies = []netip.Prefix{netip.MustParsePrefix("10.0.0.0/8")}
	})
	_, _, err := h.dial(from("198.51.100.1"))
	require.NoError(t, err)
	assert.Equal(t, []byte{127, 0, 0, 1}, (<-header)[16:20])
}

func TestLastBytesArriveBeforeTheClose(t *testing.T) {
	const size = 1 << 20
	last := noise(5, size)
	h := start(t, gameServer(t, func(p player) { _, _ = p.Write(last) }), nil)

	for range 20 {
		browser := h.connect()
		got, err := readAll(t, browser)
		assert.Equal(t, websocket.StatusNormalClosure, websocket.CloseStatus(err), "%v", err)
		assert.True(t, bytes.Equal(last, got), "got %d of %d bytes", len(got), size)
	}
}

// Canary shuts the socket down before it closes it, also when bytes of the player are still unread.
func TestServerThatShutsDownWhileThePlayerSendsIsANormalEnd(t *testing.T) {
	h := start(t, gameServer(t, func(p player) {
		_, _ = io.ReadFull(p, make([]byte, 1))
		_, _ = p.Write([]byte("you are banned"))
		_ = p.CloseWrite()
		_ = p.CloseRead()
	}), nil)
	browser := h.connect()
	var sending sync.WaitGroup
	sending.Go(func() {
		for browser.Write(context.Background(), websocket.MessageBinary, []byte("walk")) == nil {
			time.Sleep(time.Millisecond)
		}
	})
	got, err := readAll(t, browser)
	sending.Wait()
	assert.Equal(t, "you are banned", string(got))
	assert.Equal(t, websocket.StatusNormalClosure, websocket.CloseStatus(err), "%v", err)
}

func TestBrowserCloseReachesTheServerWithTheLastBytes(t *testing.T) {
	received := make(chan string, 1)
	h := start(t, gameServer(t, func(p player) {
		data, err := io.ReadAll(p)
		assert.NoError(t, err)
		for range 3 {
			_, err = p.Write([]byte("never read by the browser"))
			assert.NoError(t, err, "the server may finish what it is saying")
			time.Sleep(50 * time.Millisecond)
		}
		received <- string(data)
	}), nil)
	browser := h.connect()
	require.NoError(t, browser.Write(context.Background(), websocket.MessageBinary, []byte("logout")))
	started := time.Now()
	require.NoError(t, browser.Close(websocket.StatusNormalClosure, ""))
	assert.Equal(t, "logout", <-received)
	assert.Less(t, time.Since(started), time.Second)
	h.eventually(h.metric(`game_gateway_closed_total{reason="browser_left"} 1`), "closed")
}

func TestVanishedBrowserEndsTheServerConnection(t *testing.T) {
	ended := make(chan struct{})
	h := start(t, gameServer(t, func(p player) {
		_, _ = io.Copy(io.Discard, p)
		close(ended)
	}), nil)
	browser := h.connect()
	h.eventually(h.metric("game_gateway_connections_open 1"), "open")
	_ = browser.CloseNow()
	select {
	case <-ended:
	case <-time.After(time.Second):
		t.Fatal("the game server still has the connection")
	}
}

func TestBrokenServerConnection(t *testing.T) {
	h := start(t, gameServer(t, func(p player) {
		_, _ = io.ReadFull(p, make([]byte, 4))
		_ = p.SetLinger(0)
	}), nil)
	browser := h.connect()
	require.NoError(t, browser.Write(context.Background(), websocket.MessageBinary, []byte("boom")))
	assert.Equal(t, websocket.StatusInternalError, closeError(t, browser).Code)
}

// While the player sends, the kernel reports the broken connection to the write and not to the read.
func TestBrokenServerConnectionWhileThePlayerSends(t *testing.T) {
	h := start(t, gameServer(t, func(p player) {
		_, _ = io.ReadFull(p, make([]byte, 400))
		_ = p.SetLinger(0)
	}), nil)
	for range 30 {
		browser := h.connect()
		var sending sync.WaitGroup
		sending.Go(func() {
			for browser.Write(context.Background(), websocket.MessageBinary, []byte("walk")) == nil {
			}
		})
		assert.Equal(t, websocket.StatusInternalError, closeError(t, browser).Code)
		sending.Wait()
	}
}

func TestServerNotReachable(t *testing.T) {
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	require.NoError(t, err)
	address := listener.Addr().String()
	require.NoError(t, listener.Close())

	h := start(t, address, nil)
	browser := h.connect()
	assert.Equal(t, Subprotocol, browser.Subprotocol())
	assert.Equal(t, websocket.StatusTryAgainLater, closeError(t, browser).Code)
	h.eventually(h.metric("game_gateway_dial_failures_total 1"), "counted")
	h.eventually(h.metric("game_gateway_connections_open 0"), "released")
}

func TestTextFrameIsRefused(t *testing.T) {
	h := start(t, gameServer(t, echo), nil)
	browser := h.connect()
	require.NoError(t, browser.Write(context.Background(), websocket.MessageText, []byte("hello")))
	assert.Equal(t, websocket.StatusUnsupportedData, closeError(t, browser).Code)
}

// receiving limits how much the kernel takes for a browser that does not read.
func receiving(buffer int) *http.Transport {
	return &http.Transport{DialContext: func(ctx context.Context, network, address string) (net.Conn, error) {
		connection, err := (&net.Dialer{}).DialContext(ctx, network, address)
		if err == nil {
			err = connection.(*net.TCPConn).SetReadBuffer(buffer)
		}
		return connection, err
	}}
}

func TestSlowBrowserHoldsTheServerBackInsteadOfFillingMemory(t *testing.T) {
	var sent atomic.Int64
	h := start(t, gameServer(t, func(p player) {
		_ = p.SetWriteBuffer(64 << 10)
		chunk := make([]byte, 64<<10)
		for {
			n, err := p.Write(chunk)
			sent.Add(int64(n))
			if err != nil {
				return
			}
		}
	}), func(config *Config) { config.Timing.BrowserWrite = 3 * time.Second })

	transport := receiving(64 << 10)
	defer transport.CloseIdleConnections()
	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	_, _, err := h.dial(func(options *websocket.DialOptions) { options.HTTPClient = &http.Client{Transport: transport} })
	require.NoError(t, err)

	time.Sleep(time.Second)
	stuckAt := sent.Load()
	time.Sleep(time.Second)
	runtime.GC()
	runtime.ReadMemStats(&after)
	assert.Equal(t, stuckAt, sent.Load(), "the game server may not send on while the browser reads nothing")
	assert.Less(t, stuckAt, int64(1<<20))
	assert.Less(t, int64(after.HeapAlloc)-int64(before.HeapAlloc), int64(1<<20))

	h.eventually(h.metric(`game_gateway_closed_total{reason="browser_too_slow"} 1`), "given up")
	h.eventually(h.metric("game_gateway_connections_open 0"), "released")
}

// A stall longer than the 5 s that the library gives a ping or a close, over sizes that leave the socket buffer
// anywhere between empty and full.
func TestBrowserThatStallsGetsEverythingAndTheClose(t *testing.T) {
	const step = 32 << 10
	h := start(t, gameServer(t, func(p player) {
		size := int(p.header[19]) * step
		for sent := 0; sent < size; sent += 4 << 10 {
			_, _ = p.Write(make([]byte, 4<<10))
			time.Sleep(5 * time.Millisecond)
		}
		_ = p.CloseWrite()
		_, _ = io.Copy(io.Discard, p)
	}), func(config *Config) { config.Timing.Ping = 300 * time.Millisecond })

	transport := receiving(256 << 10)
	defer transport.CloseIdleConnections()
	var browsers sync.WaitGroup
	for i := 1; i <= 40; i++ {
		browser, _, err := h.dial(func(options *websocket.DialOptions) {
			options.HTTPClient = &http.Client{Transport: transport}
			options.HTTPHeader.Set("X-Forwarded-For", fmt.Sprintf("203.0.113.%d", i))
		})
		require.NoError(t, err)
		browsers.Go(func() {
			for browser.Write(context.Background(), websocket.MessageBinary, []byte("walk")) == nil {
				time.Sleep(200 * time.Millisecond)
			}
		})
		browsers.Go(func() {
			time.Sleep(9 * time.Second)
			got, err := readAll(t, browser)
			assert.Equal(t, websocket.StatusNormalClosure, websocket.CloseStatus(err), "size %d: %v", i*step, err)
			assert.Equal(t, i*step, len(got))
		})
	}
	browsers.Wait()
}

func TestStalledServerIsGivenUp(t *testing.T) {
	release := make(chan struct{})
	h := start(t, gameServer(t, func(player) { <-release }), func(config *Config) {
		config.Timing.BackendWrite = 2 * time.Second
		config.Timing.BackendLinger = 100 * time.Millisecond
	})
	defer close(release)
	browser := h.connect()
	var sending sync.WaitGroup
	defer sending.Wait()
	sending.Go(func() {
		chunk := make([]byte, 64<<10)
		for browser.Write(context.Background(), websocket.MessageBinary, chunk) == nil {
		}
	})
	time.Sleep(time.Second)
	assert.Less(t, h.gateway.metrics.bytesUp.Load(), int64(1<<20), "a stalled game server may not fill memory")
	assert.Equal(t, websocket.StatusInternalError, closeError(t, browser).Code)
}

func TestPingKeepsAnswerersAndDropsTheSilent(t *testing.T) {
	h := start(t, gameServer(t, echo), func(config *Config) {
		config.Timing.Ping = 50 * time.Millisecond
		config.Timing.BrowserSilence = 400 * time.Millisecond
	})
	answers := h.connect()
	var reading sync.WaitGroup
	reading.Go(func() { _, _ = readAll(t, answers) })
	silent := h.connect()
	_ = silent

	h.eventually(h.metric(`game_gateway_closed_total{reason="browser_silent"} 1`), "the silent one goes")
	time.Sleep(600 * time.Millisecond)
	assert.True(t, h.metric("game_gateway_connections_open 1")(), "the one that answers stays")
	_ = answers.CloseNow()
	reading.Wait()
}

func TestOnlyAllowedOrigins(t *testing.T) {
	h := start(t, gameServer(t, echo), nil)
	for _, origin := range []string{"", "null", "https://evil.example.com", "http://play.example.com", testOrigin + ":8443", testOrigin + ".evil.com", strings.Replace(h.url, "ws://", "http://", 1)} {
		_, response, err := h.dial(func(options *websocket.DialOptions) {
			options.HTTPHeader.Del("Origin")
			if origin != "" {
				options.HTTPHeader.Set("Origin", origin)
			}
		})
		require.Error(t, err, origin)
		assert.Equal(t, http.StatusForbidden, response.StatusCode, origin)
	}
	assert.True(t, h.metric(`game_gateway_refused_total{reason="origin"} 7`)())
	assert.Equal(t, "x", exchange(t, h.connect(), "x"))
}

func TestLimitsRefuseWithAReasonAndAreReleased(t *testing.T) {
	h := start(t, gameServer(t, echo), func(config *Config) { config.Limits.OpenPerIP = 2 })
	first := h.connect()
	h.connect()

	third := h.connect()
	closed := closeError(t, third)
	assert.Equal(t, websocket.StatusPolicyViolation, closed.Code)
	assert.Equal(t, refusedOpenPerIP, closed.Reason)

	_, _, err := h.dial(from("203.0.113.10"))
	require.NoError(t, err)
	h.eventually(h.metric("game_gateway_connections_open 3"), "another address gets in")

	require.NoError(t, first.Close(websocket.StatusNormalClosure, ""))
	h.eventually(h.metric("game_gateway_connections_open 2"), "released")
	assert.Equal(t, "x", exchange(t, h.connect(), "x"))
}

func TestAddressTheGameServerCannotKeep(t *testing.T) {
	h := start(t, gameServer(t, echo), nil)
	browser, _, err := h.dial(from("2001:db8::1"))
	require.NoError(t, err)
	assert.Equal(t, websocket.CloseError{Code: websocket.StatusPolicyViolation, Reason: refusedAddress}, closeError(t, browser))
}

func TestShutdownTellsBrowsers(t *testing.T) {
	playing, ended := make(chan struct{}, 3), make(chan struct{}, 3)
	h := start(t, gameServer(t, func(p player) {
		playing <- struct{}{}
		_, _ = io.Copy(io.Discard, p)
		ended <- struct{}{}
	}), nil)
	codes := make(chan websocket.StatusCode, 3)
	var reading sync.WaitGroup
	for range 3 {
		browser := h.connect()
		reading.Go(func() {
			_, err := readAll(t, browser)
			codes <- websocket.CloseStatus(err)
		})
	}
	for range 3 {
		<-playing
	}

	started := time.Now()
	h.stop()
	reading.Wait()
	assert.Less(t, time.Since(started), 2*time.Second)
	for range 3 {
		assert.Equal(t, websocket.StatusGoingAway, <-codes)
		<-ended
	}
	_, _, err := h.dial(nil)
	assert.Error(t, err)
}

func TestInternalPort(t *testing.T) {
	h := start(t, gameServer(t, echo), nil)
	h.connect()
	h.eventually(h.metric("game_gateway_connections_open 1"), "open")

	get := func(path string) (int, string) {
		response, err := http.Get(h.internal + path)
		require.NoError(t, err)
		defer func() { _ = response.Body.Close() }()
		body, err := io.ReadAll(response.Body)
		require.NoError(t, err)
		return response.StatusCode, string(body)
	}
	status, body := get("/health")
	assert.Equal(t, http.StatusOK, status)
	assert.Equal(t, "ok\n", body)
	_, body = get("/metrics")
	assert.Contains(t, body, "game_gateway_connections_open 1\n")
	assert.Contains(t, body, `game_gateway_connection_duration_seconds_bucket{le="+Inf"} 0`)

	for _, path := range []string{"/health", "/metrics", "/", "/play/ws/x"} {
		recorder := httptest.NewRecorder()
		h.gateway.Handler().ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, path, nil))
		assert.Equal(t, http.StatusNotFound, recorder.Code, path)
	}
}

func TestServerErrorsAreStructuredLogLines(t *testing.T) {
	h := start(t, gameServer(t, echo), nil)
	h.gateway.httpServer(http.NotFoundHandler()).ErrorLog.Print("http: panic\nstack")
	assert.Contains(t, h.log.String(), `level=WARN msg="http: panic\nstack"`)
}

func TestLogNamesTheConnectionButNeverItsBytes(t *testing.T) {
	h := start(t, gameServer(t, echo), nil)
	browser := h.connect()
	exchange(t, browser, "secret-password")
	require.NoError(t, browser.Close(websocket.StatusNormalClosure, "bye"))
	h.stop()

	log := h.log.String()
	assert.NotContains(t, log, "secret")
	assert.Contains(t, log, `msg="connection open" id=1 ip=203.0.113.9 open=1`)
	assert.Contains(t, log, `msg="connection closed" id=1 ip=203.0.113.9 reason=browser_left code=0 seconds=0 bytes_to_server=15 bytes_to_browser=15`)
}

func TestRefusalsAreLoggedOncePerSecond(t *testing.T) {
	h := start(t, gameServer(t, echo), nil)
	for range 20 {
		h.gateway.refused(playerA, refusedOrigin)
	}
	assert.LessOrEqual(t, strings.Count(h.log.String(), "connection refused"), 2)
	assert.True(t, h.metric(`game_gateway_refused_total{reason="origin"} 20`)())
}
