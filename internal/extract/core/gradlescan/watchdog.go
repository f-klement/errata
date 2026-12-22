package gradlescan

// stepsPerByte and minSteps bound the steps a scan takes: every loop of
// the scan ticks a watchdog, and a scan of n bytes stops after
// stepsPerByte*n+minSteps ticks. A scan takes a few ticks a byte, a token
// read, a statement begun, a byte of a string decoded, so no file comes
// near the bound; it holds the scan to time in proportion to the file
// should a fault of errata's keep a loop from moving on.
const (
	stepsPerByte = 64
	minSteps     = 4096
)

// stopScan is the panic a watchdog stops a scan with, at the line the scan
// had reached, which Scan recovers as an *Error.
type stopScan struct{ line int }

// watchdog counts the steps of a scan against its limit.
type watchdog struct{ steps, limit int }

func newWatchdog(size int) *watchdog { return &watchdog{limit: stepsPerByte*size + minSteps} }

// tick counts a step at line, and stops the scan there past the limit.
func (w *watchdog) tick(line int) {
	if w.steps++; w.steps > w.limit {
		panic(stopScan{line: max(line, 1)})
	}
}

// stopped turns a watchdog's stop into the scan's error, and lets any
// other panic go on.
func stopped(err *error) {
	r := recover()
	if r == nil {
		return
	}
	stop, ok := r.(stopScan)
	if !ok {
		panic(r)
	}
	*err = &Error{Line: stop.line, Msg: "errata stopped the scan here: it took more steps than a file of this size takes, a fault of errata's to report"}
}
