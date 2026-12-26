package gateway

import (
	"net/netip"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var (
	playerA = netip.MustParseAddr("203.0.113.1")
	playerB = netip.MustParseAddr("203.0.113.2")
	playerC = netip.MustParseAddr("203.0.113.3")
)

func testGate(limits Limits) (*gate, *time.Time) {
	now := time.Unix(1_000_000, 0)
	g := newGate(limits)
	g.now = func() time.Time { return now }
	return g, &now
}

func enter(t *testing.T, g *gate, address netip.Addr) func() {
	t.Helper()
	leave, refusal := g.enter(address)
	require.Empty(t, refusal)
	return leave
}

func refusal(g *gate, address netip.Addr) string {
	_, refusal := g.enter(address)
	return refusal
}

func TestGateOpenPerAddress(t *testing.T) {
	g, _ := testGate(Limits{Open: 10, OpenPerIP: 2, NewPerMinutePerIP: 10})
	leave := enter(t, g, playerA)
	enter(t, g, playerA)
	assert.Equal(t, refusedOpenPerIP, refusal(g, playerA))
	enter(t, g, playerB)

	leave()
	leave()
	enter(t, g, playerA)
	assert.Equal(t, refusedOpenPerIP, refusal(g, playerA), "leaving twice frees one place")
}

func TestGateNewPerMinute(t *testing.T) {
	g, now := testGate(Limits{Open: 10, OpenPerIP: 10, NewPerMinutePerIP: 2})
	enter(t, g, playerA)()
	*now = now.Add(40 * time.Second)
	enter(t, g, playerA)()
	assert.Equal(t, refusedNewPerIP, refusal(g, playerA))
	enter(t, g, playerB)()

	*now = now.Add(20 * time.Second)
	enter(t, g, playerA)()
	assert.Equal(t, refusedNewPerIP, refusal(g, playerA), "only the first of the two is a minute old")
	for range 100 {
		refusal(g, playerA)
	}
	*now = now.Add(40 * time.Second)
	enter(t, g, playerA)()
}

func TestGateTotal(t *testing.T) {
	g, _ := testGate(Limits{Open: 2, OpenPerIP: 2, NewPerMinutePerIP: 10})
	leave := enter(t, g, playerA)
	enter(t, g, playerB)
	assert.Equal(t, refusedFull, refusal(g, playerC))
	leave()
	enter(t, g, playerC)
}

func TestGateForgetsVisitors(t *testing.T) {
	g, now := testGate(Limits{Open: 1000, OpenPerIP: 2, NewPerMinutePerIP: 10})
	address := playerA
	for range 500 {
		enter(t, g, address)()
		address = address.Next()
	}
	stays := enter(t, g, playerC)
	*now = now.Add(2 * time.Minute)
	enter(t, g, playerB)()
	assert.Len(t, g.visitors, 2)
	stays()
}
