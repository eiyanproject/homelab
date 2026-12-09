package sample

import "testing"

func TestClamp(t *testing.T) {
	cases := []struct{ v, lo, hi, want int }{
		{5, 0, 10, 5}, {-1, 0, 10, 0}, {11, 0, 10, 10}, {10, 0, 10, 10},
	}
	for _, c := range cases {
		got, err := Clamp(c.v, c.lo, c.hi)
		if err != nil || got != c.want {
			t.Errorf("Clamp(%d,%d,%d) = %d, %v; want %d", c.v, c.lo, c.hi, got, err, c.want)
		}
	}
	if _, err := Clamp(1, 5, 0); err == nil {
		t.Error("Clamp with an empty range: want an error")
	}
}

func TestSumEven(t *testing.T) {
	if got := SumEven([]int{1, 2, 3, 4}); got != 6 {
		t.Errorf("SumEven = %d, want 6", got)
	}
}
