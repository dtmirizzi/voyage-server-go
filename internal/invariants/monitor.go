// Package invariants provides property-based tests and a temporal invariant
// monitor for the Voyage MapleStory v83 Go server.
//
// # Temporal invariant monitor
//
// The monitor subscribes to an in-process server's packet stream (via the
// testclient package) and asserts temporal properties over the event sequence:
//
//	always(cond)              — cond must hold for every observed event
//	eventually(cond).within(d) — cond must become true within d duration
//
// Usage:
//
//	m := NewMonitor()
//	m.Always("hp in [0, maxHP]", func(e PacketEvent) bool {
//	    hp, ok := e.Stat(character.StatHP)
//	    return !ok || (hp >= 0 && hp <= e.MaxHP())
//	})
//	m.Eventually("character persisted").Within(5*time.Second)
//	m.Run(ctx, client)
//	if err := m.Wait(); err != nil { ... }
//
// # Adding new invariants
//
// To add a new invariant, call Always or Eventually on the monitor:
//
//	// Always: condition must hold for every packet.
//	m.Always("mob has at most one controller", func(e PacketEvent) bool {
//	    // check controller state...
//	    return true
//	})
//
//	// Eventually: condition must become true within the deadline.
//	m.Eventually("some event happens", func(e PacketEvent) bool {
//	    // check for the event...
//	    return found
//	}).Within(10*time.Second)
package invariants

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/dtmirizzi/voyage-go/internal/character"
	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
	"github.com/dtmirizzi/voyage-go/internal/testclient"
)

// PacketEvent wraps a testclient.PacketEvent with helper methods for extracting
// stat values and other common fields from server-to-client packets.
type PacketEvent struct {
	testclient.PacketEvent
}

// statMaskOrder is the order stat bits appear in the payload, matching
// MaplePacketCreator.writeStatChange and character.Stat* constants.
var statMaskOrder = []int32{
	0x1,      // StatSkin
	0x2,      // StatFace
	0x4,      // StatHair
	0x10,     // StatLevel
	0x20,     // StatJob
	0x40,     // StatStr
	0x80,     // StatDex
	0x100,    // StatInt
	0x200,    // StatLuk
	0x400,    // StatHP
	0x800,    // StatMaxHP
	0x1000,   // StatMP
	0x2000,   // StatMaxMP
	0x4000,   // StatAvailableAP
	0x8000,   // StatAvailableSP
	0x10000,  // StatExp
	0x20000,  // StatFame
	0x40000,  // StatMeso
	0x180008, // StatPet
	0x200000, // StatGachaExp
}

// Stat extracts an int32 stat value from a Send_STAT_CHANGED payload, returning
// the value and whether the stat was present. Works only for S->C packets with
// opcode Send_STAT_CHANGED.
//
// stat is a character.Stat constant (e.g. character.StatHP, character.StatMeso).
func (e PacketEvent) Stat(stat int32) (int32, bool) {
	if e.Opcode != uint16(opcodes.Send_STAT_CHANGED) || e.Direction != testclient.DirServerToClient {
		return 0, false
	}
	r := packet.NewReader(e.Payload)
	// Skip the character id (4 bytes).
	if r.Available() < 4 {
		return 0, false
	}
	r.ReadInt()
	// Next is the stat mask (4 bytes), then the values in mask order.
	if r.Available() < 4 {
		return 0, false
	}
	mask := int32(r.ReadInt())
	if mask == 0 {
		return 0, false
	}
	if (mask & stat) == 0 {
		return 0, false
	}
	// Read all stat values up to and including the one we want.
	var result int32
	var found bool
	for _, bit := range statMaskOrder {
		if mask&bit == 0 {
			continue
		}
		if r.Available() < 4 {
			return 0, false
		}
		val := r.ReadInt()
		if bit == stat {
			result = val
			found = true
		}
	}
	return result, found
}

// MaxHP extracts the MaxHP value from a Send_STAT_CHANGED payload, or 0 if not present.
func (e PacketEvent) MaxHP() int32 {
	v, _ := e.Stat(int32(character.StatMaxHP))
	return v
}

// MaxMP extracts the MaxMP value from a Send_STAT_CHANGED payload, or 0 if not present.
func (e PacketEvent) MaxMP() int32 {
	v, _ := e.Stat(int32(character.StatMaxMP))
	return v
}

// Meso extracts the Meso value from a Send_STAT_CHANGED payload, or 0 if not present.
func (e PacketEvent) Meso() int32 {
	v, _ := e.Stat(int32(character.StatMeso))
	return v
}

// HP extracts the HP value from a Send_STAT_CHANGED payload, or 0 if not present.
func (e PacketEvent) HP() int32 {
	v, _ := e.Stat(int32(character.StatHP))
	return v
}

// condition is a named boolean predicate over a packet event.
type condition struct {
	name  string
	check func(PacketEvent) bool
}

// invariant is a temporal property: either always or eventually.
type invariant struct {
	cond      condition
	kind      string // "always" or "eventually"
	deadline  time.Duration
	timer     *time.Timer // fires if eventually is not satisfied
	satisfied bool
	failed    bool
	lastError error
}

// Monitor observes a packet stream and checks temporal invariants.
//
// An "always" invariant fails as soon as a packet violates the condition.
// An "eventually" invariant fails if the condition is not met within the
// deadline after the monitor starts.
type Monitor struct {
	mu         sync.Mutex
	invariants []*invariant
	startTime  time.Time
	startOnce  sync.Once
	done       chan struct{}
	err        error
}

// NewMonitor returns an empty monitor. Add invariants with Always and Eventually,
// then call Run to start observing a client's packet stream.
func NewMonitor() *Monitor {
	return &Monitor{
		done: make(chan struct{}),
	}
}

// Always adds an invariant that cond must hold for every observed packet.
// The condition is checked on every PacketEvent received from the client.
func (m *Monitor) Always(name string, check func(PacketEvent) bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.invariants = append(m.invariants, &invariant{
		cond: condition{name: name, check: check},
		kind: "always",
	})
}

// Eventually adds an invariant that cond must become true within the default
// deadline (10 seconds). Call .Within(d) to set a custom deadline.
// The condition is checked on every PacketEvent; once it returns true, the
// invariant is satisfied.
func (m *Monitor) Eventually(name string, check func(PacketEvent) bool) *eventuallyBuilder {
	return &eventuallyBuilder{
		monitor: m,
		inv: &invariant{
			cond:     condition{name: name, check: check},
			kind:     "eventually",
			deadline: 10 * time.Second,
		},
	}
}

// eventuallyBuilder allows setting a custom deadline for an Eventually invariant.
type eventuallyBuilder struct {
	monitor *Monitor
	inv     *invariant
}

// Within sets the deadline for the Eventually invariant to fire.
func (b *eventuallyBuilder) Within(d time.Duration) {
	b.inv.deadline = d
	b.monitor.mu.Lock()
	defer b.monitor.mu.Unlock()
	b.monitor.invariants = append(b.monitor.invariants, b.inv)
}

// Run starts the monitor on a client's packet stream. It starts a goroutine
// that reads packets from the client and checks all invariants. Run returns
// immediately; call Wait to block until all invariants resolve or fail.
func (m *Monitor) Run(ctx context.Context, c *testclient.Client) {
	m.startOnce.Do(func() {
		m.startTime = time.Now()
	})

	go m.run(ctx, c)
}

// run is the internal goroutine that reads packets from the client.
func (m *Monitor) run(ctx context.Context, c *testclient.Client) {
	defer close(m.done)

	// Start deadline timers for eventually invariants.
	m.mu.Lock()
	for _, inv := range m.invariants {
		if inv.kind == "eventually" {
			inv := inv
			inv.timer = time.AfterFunc(inv.deadline, func() {
				m.mu.Lock()
				defer m.mu.Unlock()
				if !inv.satisfied && !inv.failed {
					inv.failed = true
					inv.lastError = fmt.Errorf("eventually %q: not satisfied within %v",
						inv.cond.name, inv.deadline)
					m.err = inv.lastError
				}
			})
		}
	}
	m.mu.Unlock()

	// Read packets in a loop.
	for {
		if ctx.Err() != nil {
			return
		}
		op, payload, err := c.RecvContext(ctx)
		if err != nil {
			// Connection closed or context canceled.
			return
		}

		ev := PacketEvent{testclient.PacketEvent{
			Direction:  testclient.DirServerToClient,
			Opcode:     uint16(op),
			OpcodeName: op.String(),
			Payload:    payload,
			Timestamp:  time.Now(),
		}}

		m.mu.Lock()
		for _, inv := range m.invariants {
			if inv.failed || (inv.kind == "eventually" && inv.satisfied) {
				continue
			}
			ok := inv.cond.check(ev)
			switch inv.kind {
			case "always":
				if !ok {
					inv.failed = true
					inv.lastError = fmt.Errorf("always %q: violated by packet %s(0x%04x)",
						inv.cond.name, ev.OpcodeName, ev.Opcode)
					m.err = inv.lastError
				}
			case "eventually":
				if ok {
					inv.satisfied = true
					if inv.timer != nil {
						inv.timer.Stop()
						inv.timer = nil
					}
				}
			}
		}
		m.mu.Unlock()
	}
}

// Wait blocks until all invariants have been resolved (either satisfied or
// failed), or until ctx is canceled. It returns the first invariant error,
// if any.
func (m *Monitor) Wait(ctx context.Context) error {
	select {
	case <-m.done:
	case <-ctx.Done():
		return ctx.Err()
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	// Check for any failed invariants.
	for _, inv := range m.invariants {
		if inv.failed {
			return inv.lastError
		}
	}

	// Check for unsatisfied eventually invariants.
	for _, inv := range m.invariants {
		if inv.kind == "eventually" && !inv.satisfied {
			return fmt.Errorf("eventually %q: client disconnected before satisfaction",
				inv.cond.name)
		}
	}

	return nil
}

// Errors returns all invariant errors, or nil if all passed.
func (m *Monitor) Errors() []error {
	m.mu.Lock()
	defer m.mu.Unlock()

	var errs []error
	for _, inv := range m.invariants {
		if inv.failed {
			errs = append(errs, inv.lastError)
		}
	}
	return errs
}

// CheckAlways returns the first error from always invariants, or nil.
func (m *Monitor) CheckAlways() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, inv := range m.invariants {
		if inv.kind == "always" && inv.failed {
			return inv.lastError
		}
	}
	return nil
}

// ErrFailed is returned when one or more invariants fail.
var ErrFailed = errors.New("invariants: one or more invariant checks failed")

// Summary returns a human-readable summary of all invariant states.
func (m *Monitor) Summary() string {
	m.mu.Lock()
	defer m.mu.Unlock()

	var s string
	for _, inv := range m.invariants {
		status := "PASS"
		if inv.failed {
			status = "FAIL"
		} else if inv.kind == "eventually" && !inv.satisfied {
			status = "PENDING"
		}
		s += fmt.Sprintf("  [%s] %s: %s\n", status, inv.kind, inv.cond.name)
		if inv.failed && inv.lastError != nil {
			s += fmt.Sprintf("       error: %v\n", inv.lastError)
		}
	}
	return s
}
