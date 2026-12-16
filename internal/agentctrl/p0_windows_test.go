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
