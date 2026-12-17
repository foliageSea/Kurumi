//go:build windows

package app

import (
	"testing"
	"time"

	"kurumi/internal/rdphost"
)

func TestLeanStartupDeadline(t *testing.T) {
	start := time.Unix(60, 0)
	limit := start.Add(leanStartupLimit)
	if got := leanStartupDeadline(rdphost.StateConnecting, start, limit); !got.Equal(limit) {
		t.Fatalf("handshake should keep the hard deadline: %v", got)
	}
	now := start.Add(5 * time.Second)
	connected := leanStartupDeadline(rdphost.StateConnected, now, limit)
	if !connected.Equal(now.Add(leanStartupGrace)) {
		t.Fatalf("connection should shorten the deadline: %v", connected)
	}
	if got := leanStartupDeadline(rdphost.StateConnected, now.Add(time.Second), connected); !got.Equal(connected) {
		t.Fatalf("repeated polls should not extend the grace period: %v", got)
	}
	if got := leanStartupDeadline(rdphost.StateConnected, limit.Add(-time.Second), limit); !got.Equal(limit) {
		t.Fatalf("late connection should not extend the hard deadline: %v", got)
	}
	for _, state := range []rdphost.State{rdphost.StateStopped, rdphost.StateError, rdphost.StateDisconnecting} {
		if got := leanStartupDeadline(state, now, limit); !got.Equal(now) {
			t.Fatalf("%v should restore immediately: %v", state, got)
		}
	}
}
