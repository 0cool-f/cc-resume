//go:build race

package secrets

// raceEnabled is set when the race detector is on; CPU-bound differential
// tests then run fewer cases, since they check no concurrency.
const raceEnabled = true
