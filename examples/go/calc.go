// Package sample is what the shared Go workflow is tested on.
package sample

import "errors"

// Clamp limits v to [lo, hi].
func Clamp(v, lo, hi int) (int, error) {
	if lo > hi {
		return 0, errors.New("empty range")
	}
	if v < lo {
		return lo, nil
	}
	if v > hi {
		return hi, nil
	}
	return v, nil
}

// SumEven adds the even numbers.
func SumEven(xs []int) int {
	total := 0
	for _, x := range xs {
		if x%2 == 0 {
			total += x
		}
	}
	return total
}
