package app

import (
	"testing"
	"time"
)

func TestAgentRetry(t *testing.T) {
	var r agentRetryState
	now := time.Now()
	if !r.begin(now, true, false) || r.begin(now, true, true) {
		t.Fatal("expected single flight")
	}
	r.busy = false
	if r.begin(now, true, false) || !r.begin(now, true, true) {
		t.Fatal("manual retry should bypass backoff")
	}
	r.busy = false
	for range 10 {
		now = now.Add(time.Minute)
		if !r.begin(now, true, false) {
			t.Fatal("retry not due")
		}
		r.busy = false
	}
	if r.delay != time.Minute || r.begin(now, false, false) || !r.begin(now, true, false) || r.delay != 5*time.Second {
		t.Fatal("retry cap/reset failed")
	}
}
