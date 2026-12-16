package mcpserver

import (
	"context"
	"encoding/json"
	"kurumi/internal/agentctrl"
	"strings"
	"testing"
)

func TestP1Screen(t *testing.T) {
	s := New("test", &mockBackend{})
	for _, tool := range []string{"desktop_inspect", "screen_capture"} {
		for _, args := range []string{`{"quality":200}`, `{"max_width":0}`, `{"quality":0}`, `{"format":"gif"}`, `{"region":{"width":1,"height":1}}`} {
			if !s.executeTool(context.Background(), tool, json.RawMessage(args)).IsError {
				t.Fatal(tool, args)
			}
		}
	}
	r := s.screenResult(context.Background(), agentctrl.ScreenCaptureResult{Requested: &agentctrl.CaptureRegion{Width: 100}, Actual: &agentctrl.CaptureRegion{Width: 50}}, false)
	if !strings.Contains(r.Content[1].Text, `"clipped":true`) {
		t.Fatal(r)
	}
}
