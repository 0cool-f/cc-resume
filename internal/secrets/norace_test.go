//go:build !race

package secrets

// slowdown scales the time limits of the performance tests; see race_test.go.
const slowdown = 1

const raceEnabled = false
