//go:build race

package secrets

// slowdown scales the time limits of the performance tests, which the race
// detector slows by an order of magnitude.
const slowdown = 10

// raceEnabled is set when the race detector is on; CPU-bound differential
// tests then run fewer cases, since they check no concurrency.
const raceEnabled = true
