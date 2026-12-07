//go:build linux

package gpu

import "testing"

func TestParseFirstCPU(t *testing.T) {
	cases := map[string]int{
		"0":     0,
		"0\n":   0,
		"2-7":   2,
		"4,8":   4,
		" 3-5 ": 3,
		"":      0,
	}
	for in, want := range cases {
		if got := parseFirstCPU(in); got != want {
			t.Fatalf("parseFirstCPU(%q) = %d, want %d", in, got, want)
		}
	}
}
