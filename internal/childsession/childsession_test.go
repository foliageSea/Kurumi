//go:build windows

package childsession

import (
	"testing"
)

func TestCheckEnvironment(t *testing.T) {
	rep := CheckEnvironment()
	if rep.OSProductName == "" {
		t.Error("expected non-empty OSProductName")
	}
	if rep.CurrentSessionID == 0 {
		t.Logf("current session ID is 0 (possibly service context)")
	}
	if !rep.MstscaxPresent {
		t.Error("expected mstscax.dll to exist on Windows")
	}
	if !rep.AtlPresent {
		t.Error("expected atl.dll to exist on Windows")
	}
	t.Logf("EnvReport: OS=%q Edition=%q Build=%s Supported=%v Enabled=%v SuppressOK=%v Elevated=%v CurrentSID=%d ChildSID=%d",
		rep.OSProductName, rep.EditionID, rep.BuildNumber, rep.EditionSupported,
		rep.ChildSessionsEnabled, rep.SuppressMinimizedOK, rep.IsElevated,
		rep.CurrentSessionID, rep.ChildSessionID)
}

func TestListCurrentSessionProcesses(t *testing.T) {
	sid, err := GetCurrentSessionID()
	if err != nil {
		t.Fatalf("GetCurrentSessionID failed: %v", err)
	}
	procs, err := ListSessionProcesses(sid)
	if err != nil {
		t.Fatalf("ListSessionProcesses failed: %v", err)
	}
	if len(procs) == 0 {
		t.Fatalf("expected at least 1 process in session %d", sid)
	}
	t.Logf("found %d processes in session %d (top: %s, %s)", len(procs), sid, procs[0].Name, FormatBytes(procs[0].MemoryBytes))
}

func TestFormatBytes(t *testing.T) {
	if got := FormatBytes(512); got != "512 B" {
		t.Fatalf("got %q", got)
	}
	if got := FormatBytes(2048); got != "2 KB" {
		t.Fatalf("got %q", got)
	}
	if got := FormatBytes(15 * 1024 * 1024); got != "15.0 MB" {
		t.Fatalf("got %q", got)
	}
}
