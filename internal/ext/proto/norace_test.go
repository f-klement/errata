//go:build !race

package proto

// raceEnabled is whether the tests run under the race detector, which
// slows a test's reads several times over.
const raceEnabled = false
