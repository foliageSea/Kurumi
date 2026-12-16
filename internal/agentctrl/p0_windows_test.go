package agentctrl

import (
	"errors"
	"strings"
	"testing"
)

func TestTypeBatches(t *testing.T) {
	var sizes []int
	err := typeBatches(strings.Repeat("a", 31)+"😀"+string(rune(10))+string(rune(9)), func(b []winKeybdInput) error { sizes = append(sizes, len(b)); return nil })
	if err != nil || len(sizes) != 2 || sizes[0] != 62 || sizes[1] != 8 {
		t.Fatal(sizes, err)
	}
	calls := 0
	stop := errors.New("focus changed")
	err = typeBatches(strings.Repeat("中", 100), func([]winKeybdInput) error { calls++; return stop })
	if calls != 1 || !errors.Is(err, stop) {
		t.Fatal(calls, err)
	}
}

func TestP0Bounds(t *testing.T) {
	for _, p := range [][2]int{{-1, -1}, {1600, 0}, {0, 900}, {99999, 99999}, {int(^uint(0) >> 1), 0}} {
		if _, _, err := mapPoint(p[0], p[1], 0, 0, 1600, 900); err == nil {
			t.Fatal(p)
		}
	}
	x, y, err := mapPoint(-1600, 0, -1600, 0, 3200, 900)
	if err != nil || x != 0 || y != 0 {
		t.Fatal(x, y, err)
	}
	x, y, err = mapPoint(1599, 899, -1600, 0, 3200, 900)
	if err != nil || x != 65535 || y != 65535 {
		t.Fatal(x, y, err)
	}
}

func TestP1Clip(t *testing.T) {
	b := CaptureRegion{0, 0, 1600, 900}
	r, err := clipRegion(&CaptureRegion{1500, 800, 500, 500}, b)
	if err != nil || r != (CaptureRegion{1500, 800, 100, 100}) {
		t.Fatal(r, err)
	}
	for _, x := range []int{1600, int(^uint(0) >> 1)} {
		if _, err := clipRegion(&CaptureRegion{x, 0, 10, 10}, b); err == nil {
			t.Fatal(x)
		}
	}
}
