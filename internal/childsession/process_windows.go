//go:build windows

package childsession

import (
	"fmt"
	"sort"
	"strings"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// ProcessInfo represents a running process inside a Windows session.
type ProcessInfo struct {
	PID         uint32
	ParentPID   uint32
	SessionID   uint32
	Name        string
	ExePath     string
	MemoryBytes uint64
	ThreadCount uint32
	StartTime   time.Time
}

type processMemoryCounters struct {
	CB                         uint32
	PageFaultCount             uint32
	PeakWorkingSetSize         uintptr
	WorkingSetSize             uintptr
	QuotaPeakPagedPoolUsage    uintptr
	QuotaPagedPoolUsage        uintptr
	QuotaPeakNonPagedPoolUsage uintptr
	QuotaNonPagedPoolUsage     uintptr
	PagefileUsage              uintptr
	PeakPagefileUsage          uintptr
}

// ListSessionProcesses enumerates all running processes belonging to sessionID.
func ListSessionProcesses(sessionID uint32) ([]ProcessInfo, error) {
	if sessionID == 0 || sessionID == invalidSessionID {
		return nil, nil
	}

	snap, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return nil, fmt.Errorf("CreateToolhelp32Snapshot 失败: %w", err)
	}
	defer windows.CloseHandle(snap)

	var entry windows.ProcessEntry32
	entry.Size = uint32(unsafe.Sizeof(entry))

	if err := windows.Process32First(snap, &entry); err != nil {
		return nil, fmt.Errorf("Process32First 失败: %w", err)
	}

	procs := make([]ProcessInfo, 0, 32)
	for {
		sid, err := ProcessSessionID(entry.ProcessID)
		if err == nil && sid == sessionID {
			info := ProcessInfo{
				PID:         entry.ProcessID,
				ParentPID:   entry.ParentProcessID,
				SessionID:   sid,
				Name:        windows.UTF16ToString(entry.ExeFile[:]),
				ThreadCount: entry.Threads,
			}
			enrichProcessInfo(&info)
			procs = append(procs, info)
		}
		if err := windows.Process32Next(snap, &entry); err != nil {
			break
		}
	}

	sort.Slice(procs, func(i, j int) bool {
		if procs[i].MemoryBytes != procs[j].MemoryBytes {
			return procs[i].MemoryBytes > procs[j].MemoryBytes
		}
		return strings.ToLower(procs[i].Name) < strings.ToLower(procs[j].Name)
	})
	return procs, nil
}

func enrichProcessInfo(info *ProcessInfo) {
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, info.PID)
	if err != nil {
		return
	}
	defer windows.CloseHandle(h)

	// Query executable full path.
	buf := make([]uint16, 1024)
	size := uint32(len(buf))
	if err := windows.QueryFullProcessImageName(h, 0, &buf[0], &size); err == nil && size > 0 {
		info.ExePath = windows.UTF16ToString(buf[:size])
	}

	// Query working set memory via K32GetProcessMemoryInfo.
	var pmc processMemoryCounters
	pmc.CB = uint32(unsafe.Sizeof(pmc))
	if r1, _, _ := procK32GetProcessMemoryInfo.Call(
		uintptr(h),
		uintptr(unsafe.Pointer(&pmc)),
		uintptr(pmc.CB),
	); r1 != 0 {
		info.MemoryBytes = uint64(pmc.WorkingSetSize)
	}

	// Query creation time.
	var creation, exit, kernel, user windows.Filetime
	if err := windows.GetProcessTimes(h, &creation, &exit, &kernel, &user); err == nil {
		if nsec := creation.Nanoseconds(); nsec > 0 {
			info.StartTime = time.Unix(0, nsec)
		}
	}
}

// TerminateProcess forcefully terminates a single process by PID.
func TerminateProcess(pid uint32) error {
	if pid == 0 {
		return fmt.Errorf("无效的 PID: 0")
	}
	h, err := windows.OpenProcess(windows.PROCESS_TERMINATE, false, pid)
	if err != nil {
		return fmt.Errorf("无法打开进程 %d（可能需要管理员权限）: %w", pid, err)
	}
	defer windows.CloseHandle(h)

	if err := windows.TerminateProcess(h, 1); err != nil {
		return fmt.Errorf("结束进程 %d 失败: %w", pid, err)
	}
	return nil
}

// TerminateProcessTree terminates the target PID and all of its descendant processes inside sessionID.
// Returns the number of processes terminated.
func TerminateProcessTree(sessionID, rootPID uint32) (int, error) {
	procs, err := ListSessionProcesses(sessionID)
	if err != nil {
		// Fallback to killing just rootPID.
		if kerr := TerminateProcess(rootPID); kerr != nil {
			return 0, kerr
		}
		return 1, nil
	}

	childrenMap := make(map[uint32][]uint32)
	for _, p := range procs {
		childrenMap[p.ParentPID] = append(childrenMap[p.ParentPID], p.PID)
	}

	// Collect descendants in post-order (children before parent).
	visited := make(map[uint32]bool)
	var order []uint32
	var collect func(pid uint32)
	collect = func(pid uint32) {
		if visited[pid] {
			return
		}
		visited[pid] = true
		for _, child := range childrenMap[pid] {
			collect(child)
		}
		order = append(order, pid)
	}
	collect(rootPID)

	killed := 0
	var firstErr error
	for _, pid := range order {
		if err := TerminateProcess(pid); err != nil {
			if firstErr == nil {
				firstErr = err
			}
		} else {
			killed++
		}
	}
	if killed == 0 && firstErr != nil {
		return 0, firstErr
	}
	return killed, nil
}

// FormatBytes formats a byte count into human-readable units.
func FormatBytes(b uint64) string {
	const (
		kb = 1024
		mb = 1024 * kb
		gb = 1024 * mb
	)
	switch {
	case b >= gb:
		return fmt.Sprintf("%.2f GB", float64(b)/float64(gb))
	case b >= mb:
		return fmt.Sprintf("%.1f MB", float64(b)/float64(mb))
	case b >= kb:
		return fmt.Sprintf("%.0f KB", float64(b)/float64(kb))
	default:
		return fmt.Sprintf("%d B", b)
	}
}

// FormatUptime formats how long a process has been running.
func FormatUptime(start time.Time) string {
	if start.IsZero() {
		return "-"
	}
	d := time.Since(start)
	if d < 0 {
		return "0s"
	}
	if d >= time.Hour {
		h := int(d.Hours())
		m := int(d.Minutes()) % 60
		return fmt.Sprintf("%dh %dm", h, m)
	}
	if d >= time.Minute {
		m := int(d.Minutes())
		s := int(d.Seconds()) % 60
		return fmt.Sprintf("%dm %ds", m, s)
	}
	return fmt.Sprintf("%ds", int(d.Seconds()))
}
