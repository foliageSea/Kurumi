package inputbridge

import "testing"

func TestAgentSingleton(t *testing.T) {
	release, err := AcquireAgent()
	if err != nil || release == nil {
		t.Fatalf("first lock: %v", err)
	}
	defer release()
	if duplicate, err := AcquireAgent(); err != nil || duplicate != nil {
		t.Fatalf("duplicate lock: %v", err)
	}
}
