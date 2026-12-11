package api

import "testing"

func TestMaskPhone(t *testing.T) {
	for in, want := range map[string]string{
		"+62857****2681": "+62857****2681",
		"+6285712342681": "+628****81",
		"0857-1234-2681": "+085****81",
		"123":            "****",
		"":               "****",
	} {
		if got := maskPhone(in); got != want {
			t.Errorf("maskPhone(%q) = %q, want %q", in, got, want)
		}
	}
}
