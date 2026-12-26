package gateway

import (
	"net/netip"
	"sync"
	"time"
)

const newWindow = time.Minute

type visitor struct {
	open int
	// started holds the times of the last admissions, at most Limits.NewPerMinutePerIP of them.
	started []time.Time
}

func (v *visitor) forget(before time.Time) {
	keep := 0
	for keep < len(v.started) && !v.started[keep].After(before) {
		keep++
	}
	v.started = append(v.started[:0], v.started[keep:]...)
}

type gate struct {
	limits Limits
	now    func() time.Time

	mu        sync.Mutex
	open      int
	visitors  map[netip.Addr]*visitor
	lastSweep time.Time
}

func newGate(limits Limits) *gate {
	return &gate{limits: limits, now: time.Now, visitors: map[netip.Addr]*visitor{}}
}

// enter gives a place to address, or the limit that refuses it. Refused attempts do not count as new
// connections, or a page that keeps retrying would never get in again.
func (g *gate) enter(address netip.Addr) (leave func(), refusal string) {
	g.mu.Lock()
	defer g.mu.Unlock()

	now := g.now()
	g.sweep(now)

	if g.open >= g.limits.Open {
		return nil, refusedFull
	}
	known := g.visitors[address]
	if known == nil {
		known = &visitor{}
	}
	known.forget(now.Add(-newWindow))
	switch {
	case known.open >= g.limits.OpenPerIP:
		return nil, refusedOpenPerIP
	case len(known.started) >= g.limits.NewPerMinutePerIP:
		return nil, refusedNewPerIP
	}

	known.open++
	known.started = append(known.started, now)
	g.visitors[address] = known
	g.open++
	return sync.OnceFunc(func() {
		g.mu.Lock()
		defer g.mu.Unlock()
		known.open--
		g.open--
	}), ""
}

func (g *gate) sweep(now time.Time) {
	if now.Sub(g.lastSweep) < newWindow {
		return
	}
	g.lastSweep = now
	for address, known := range g.visitors {
		known.forget(now.Add(-newWindow))
		if known.open == 0 && len(known.started) == 0 {
			delete(g.visitors, address)
		}
	}
}
