package simplefin

import "testing"

func TestCents(t *testing.T) {
	for in, want := range map[string]int64{
		"12.34": 1234, "-12.34": -1234, "0": 0, "": 0, "100": 10000,
		"1.005": 101, "-1.005": -101, "-0.004": 0, "24851.19": 2485119,
	} {
		got, err := Cents(in)
		if err != nil || got != want {
			t.Errorf("Cents(%q) = %d, %v; want %d", in, got, err, want)
		}
	}
	if _, err := Cents("abc"); err == nil {
		t.Error("Cents(abc) should fail")
	}
}
