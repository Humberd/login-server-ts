package gateway

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"
	"golang.org/x/time/rate"
)

const (
	Path        = "/play/ws"
	Subprotocol = "binary"

	// The library waits up to 10 s for a browser to take and answer a close.
	stopTimeout = 12 * time.Second
)

type socketKey struct{}

type Gateway struct {
	config  Config
	log     *slog.Logger
	gate    *gate
	metrics *metrics
	lastID  atomic.Uint64

	stop     context.Context
	stopNow  context.CancelFunc
	mu       sync.Mutex
	stopping bool
	sessions sync.WaitGroup

	farewells       chan struct{}
	refusalLog      rate.Sometimes
	refusalsSkipped atomic.Int64
}

func New(config Config, log *slog.Logger) *Gateway {
	stop, stopNow := context.WithCancel(context.Background())
	return &Gateway{
		config:     config,
		log:        log,
		gate:       newGate(config.Limits),
		metrics:    newMetrics(),
		stop:       stop,
		stopNow:    stopNow,
		farewells:  make(chan struct{}, config.Limits.Open),
		refusalLog: rate.Sometimes{Interval: time.Second},
	}
}

// Run serves until ctx ends, then tells every browser that the gateway goes away and returns.
func (g *Gateway) Run(ctx context.Context) error {
	public, err := net.Listen("tcp", g.config.Listen)
	if err != nil {
		return err
	}
	internal, err := net.Listen("tcp", g.config.InternalListen)
	if err != nil {
		_ = public.Close()
		return err
	}
	g.log.Info("gateway started", "listen", public.Addr().String(), "internal", internal.Addr().String(),
		"backend", g.config.Backend, "origins", strings.Join(g.config.AllowedOrigins, ","),
		"trusted_proxies", fmt.Sprint(g.config.TrustedProxies))
	return g.serve(ctx, public, internal)
}

func (g *Gateway) serve(ctx context.Context, public, internal net.Listener) error {
	publicServer := g.httpServer(g.Handler())
	publicServer.ConnContext = func(ctx context.Context, connection net.Conn) context.Context {
		return context.WithValue(ctx, socketKey{}, connection)
	}
	internalServer := g.httpServer(g.InternalHandler())

	failed := make(chan error, 2)
	go func() { failed <- publicServer.Serve(browserListener{public}) }()
	go func() { failed <- internalServer.Serve(internal) }()

	var failure error
	select {
	case failure = <-failed:
	case <-ctx.Done():
	}

	deadline, cancel := context.WithTimeout(context.Background(), stopTimeout)
	defer cancel()
	g.stopSessions(deadline)
	_ = publicServer.Shutdown(deadline)
	_ = internalServer.Shutdown(deadline)
	g.log.Info("gateway stopped")
	return failure
}

func (g *Gateway) httpServer(handler http.Handler) *http.Server {
	return &http.Server{
		Handler:           handler,
		ErrorLog:          slog.NewLogLogger(g.log.Handler(), slog.LevelWarn),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      10 * time.Second,
		IdleTimeout:       60 * time.Second,
		MaxHeaderBytes:    16 << 10,
	}
}

func (g *Gateway) stopSessions(deadline context.Context) {
	g.mu.Lock()
	g.stopping = true
	g.mu.Unlock()
	g.stopNow()

	finished := make(chan struct{})
	go func() {
		g.sessions.Wait()
		close(finished)
	}()
	select {
	case <-finished:
	case <-deadline.Done():
		g.log.Warn("sessions still open at the end of the shutdown", "open", g.metrics.open.Load())
	}
}

func (g *Gateway) begin() bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.stopping {
		return false
	}
	g.sessions.Add(1)
	return true
}

func (g *Gateway) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc(Path, g.play)
	return mux
}

func (g *Gateway) InternalHandler() http.Handler {
	mux := http.NewServeMux()
	// Only the gateway itself: with the game server down it still has to answer browsers with a close code.
	mux.HandleFunc("GET /health", func(w http.ResponseWriter, _ *http.Request) {
		if g.stop.Err() != nil {
			http.Error(w, "stopping", http.StatusServiceUnavailable)
			return
		}
		_, _ = w.Write([]byte("ok\n"))
	})
	mux.HandleFunc("GET /metrics", func(w http.ResponseWriter, _ *http.Request) {
		// writeTo holds the lock that every ending session needs, so it never waits for the reader.
		var text bytes.Buffer
		g.metrics.writeTo(&text)
		w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
		_, _ = text.WriteTo(w)
	})
	return mux
}

func (g *Gateway) play(w http.ResponseWriter, r *http.Request) {
	if !g.begin() {
		http.Error(w, "shutting down", http.StatusServiceUnavailable)
		return
	}
	defer g.sessions.Done()

	address := clientAddress(r, g.config.TrustedProxies)
	if !slices.Contains(g.config.AllowedOrigins, strings.ToLower(r.Header.Get("Origin"))) {
		g.refused(address, refusedOrigin)
		http.Error(w, "origin not allowed", http.StatusForbidden)
		return
	}
	if !playable(address) {
		g.refuse(w, r, address, refusedAddress)
		return
	}
	leave, refusal := g.gate.enter(address)
	if refusal != "" {
		g.refuse(w, r, address, refusal)
		return
	}
	defer leave()

	s := newSession(g.config.Timing, g.metrics, r.Context().Value(socketKey{}).(*browserSocket))
	var err error
	if s.browser, err = accept(w, r, s.heard); err != nil {
		return
	}

	id, started := g.lastID.Add(1), time.Now()
	log := g.log.With("id", id, "ip", address)
	log.Info("connection open", "open", g.metrics.open.Add(1))
	defer g.metrics.open.Add(-1)

	result, dialError := s.run(g.stop, g.config.Backend, netip.AddrPortFrom(address, peerPort(r)))
	duration := time.Since(started)
	g.metrics.close(result.reason, duration)
	fields := []any{"reason", result.reason, "code", int(result.code), "seconds", int(duration.Seconds()),
		"bytes_to_server", s.bytesUp.Load(), "bytes_to_browser", s.bytesDown.Load()}
	if dialError != nil && !errors.Is(dialError, context.Canceled) {
		log.Warn("connection closed", append(fields, "error", dialError.Error())...)
		return
	}
	log.Info("connection closed", fields...)
}

// refuse accepts the WebSocket only to close it, because a page cannot see why a handshake failed.
func (g *Gateway) refuse(w http.ResponseWriter, r *http.Request, address netip.Addr, reason string) {
	select {
	case g.farewells <- struct{}{}:
		defer func() { <-g.farewells }()
	default:
		g.refused(address, refusedFlood)
		http.Error(w, "too many connections", http.StatusServiceUnavailable)
		return
	}
	g.refused(address, reason)
	browser, err := accept(w, r, func() {})
	if err != nil {
		return
	}
	_ = browser.Close(websocket.StatusPolicyViolation, reason)
}

func (g *Gateway) refused(address netip.Addr, reason string) {
	g.metrics.refuse(reason)
	logged := false
	g.refusalLog.Do(func() {
		logged = true
		g.log.Warn("connection refused", "ip", address, "reason", reason, "not_logged_before", g.refusalsSkipped.Swap(0))
	})
	if !logged {
		g.refusalsSkipped.Add(1)
	}
}

func accept(w http.ResponseWriter, r *http.Request, heard func()) (*websocket.Conn, error) {
	browser, err := websocket.Accept(w, r, &websocket.AcceptOptions{
		Subprotocols: []string{Subprotocol},
		// play has compared the whole origin; the library would also let the request's own host in.
		InsecureSkipVerify: true,
		CompressionMode:    websocket.CompressionDisabled,
		OnPongReceived:     func(context.Context, []byte) { heard() },
	})
	if err != nil {
		return nil, err
	}
	// Frames are read in small pieces and never kept whole, so their size needs no limit.
	browser.SetReadLimit(-1)
	return browser, nil
}

func peerPort(r *http.Request) uint16 {
	peer, err := netip.ParseAddrPort(r.RemoteAddr)
	if err != nil {
		return 0
	}
	return peer.Port()
}
