package main

import "math"

// RGB is a color: red, green, blue.
type RGB [3]byte

// mix blends a into b by t, from 0 to 1.
func mix(a, b RGB, t float64) (c RGB) {
	for i := range c {
		c[i] = byte(math.Round(float64(a[i]) + (float64(b[i])-float64(a[i]))*t))
	}
	return c
}
