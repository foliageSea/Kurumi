package mcpserver

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"
)

func TestHistoryDispatch(t *testing.T) {
	s := New("test", &mockBackend{})
	for _, name := range []string{"session_status", "keyboard_type", "invalid-secret"} {
		params := fmt.Sprintf(`{"name":"%s","arguments":{"text":"secret"}}`, name)
		s.dispatchRPC(context.Background(), rpcRequest{Method: "tools/call", Params: json.RawMessage(params)}, nil)
	}
	ops := s.Operations()
	if len(ops) != 3 || ops[0].Failure != "" || ops[0].Ended.Before(ops[0].Started) || ops[2].Failure == "" || strings.Contains(fmt.Sprint(ops), "secret") {
		t.Fatal(ops)
	}
}
func TestHistoryLimitsAndPairing(t *testing.T) {
	s := New("test", nil)
	s.lastCallAt = time.Now()
	for i := 1; i <= HistoryLimit+1; i++ {
		s.beginOperation(uint64(i), callToolParams{Name: "screen_capture"})
	}
	img := strings.Repeat("a", imageBudget/2+1)
	for _, id := range []uint64{4, 2} {
		s.finishOperation(id, callToolResult{Content: []contentItem{{Type: "image", Data: img}}})
	}
	ops := s.Operations()
	if len(ops) != HistoryLimit || ops[0].ID != 2 || ops[0].Image != "" || ops[2].Image == "" || !ops[1].Ended.IsZero() {
		t.Fatal("eviction or pairing failed")
	}
	// Set up three sequential calls; overlapping captures are not before/after evidence.
	ops[1].Tool, ops[1].Category = "mouse_click", "桌面"
	ops[1].Started = ops[0].Ended
	ops[1].Ended = ops[1].Started.Add(time.Millisecond)
	ops[2].Started = ops[1].Ended
	ops[2].Ended = ops[2].Started.Add(time.Millisecond)
	if NearbyFrame(ops, 1, true).ID != 2 || NearbyFrame(ops, 1, false).ID != 4 {
		t.Fatal("frame mismatch")
	}
	ops[1].Tool = "session_stop"
	if NearbyFrame(ops, 2, true).ID != 0 {
		t.Fatal("crossed session boundary")
	}
	s.ClearOperations()
	s.finishOperation(3, callToolResult{})
	if len(s.Operations()) != 0 {
		t.Fatal("late result restored cleared record")
	}
}

func TestObserverOutlivesCacheButNotClear(t *testing.T) {
	s := New("test", nil)
	var events []Operation
	s.ObserveOperations(func(op Operation) { events = append(events, op) })
	for id := 1; id <= HistoryLimit+1; id++ {
		s.lastCallAt = time.UnixMilli(int64(id))
		s.beginOperation(uint64(id), callToolParams{Name: "session_status"})
	}
	s.finishOperation(1, callToolResult{})
	if op := events[len(events)-1]; op.ID != 1 || op.Ended.IsZero() {
		t.Fatal("lost late completion after rolling eviction")
	}
	s.ClearRange(0, 0, false, func() bool { return false })
	if len(s.Operations()) != HistoryLimit {
		t.Fatal("rejected clear discarded live data")
	}
	s.ClearRange(2, 3, false, func() bool { events = nil; return true })
	s.finishOperation(2, callToolResult{})
	s.finishOperation(3, callToolResult{})
	if len(events) != 1 || events[0].ID != 3 || s.Operations()[0].ID != 3 {
		t.Fatal("range deletion leaked across boundary")
	}
}

func TestNearbyFrameBoundaries(t *testing.T) {
	start := time.Now()
	ops := []Operation{{ID: 1, Session: "1", Category: "截图", Started: start, Ended: start.Add(time.Second)}, {ID: 2, Session: "2", Started: start.Add(2 * time.Second)}}
	if NearbyFrame(ops, 1, true).ID != 0 {
		t.Fatal("crossed desktop epoch")
	}
	ops[1].Session = "1"
	ops[1].Started = start
	if NearbyFrame(ops, 1, true).ID != 0 {
		t.Fatal("overlap treated as before")
	}
}
