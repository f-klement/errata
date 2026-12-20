package serve

import (
	"fmt"
	"strconv"
	"sync"
	"time"

	"github.com/f-klement/errata/internal/plugin/wire"
)

// EachFile is the values read finds in each of files, in the files' order,
// or the first error a read returns. Each file is read with its room: what
// the files before it left of wire.MaxValues, the most an extract reply may
// hold. read stops at one value past its room and says so, naming the
// value's line, as a built in reader does; a read that returns more than
// its room anyway is refused here, so no reply holds more than the most.
func EachFile(files []wire.File, read func(f wire.File, room int) ([]wire.Value, error)) ([]wire.Value, error) {
	values := []wire.Value{}
	for _, f := range files {
		room := wire.MaxValues - len(values)
		vs, err := read(f, room)
		if err != nil {
			return nil, err
		}
		if len(vs) > room {
			return nil, fmt.Errorf("%s: the files hold more than %d values, the limit", f.Path, wire.MaxValues)
		}
		values = append(values, vs...)
	}
	return values, nil
}

// Failed is the extract reply of a read that failed with err, which makes
// the rule unknown with err's message.
func Failed(err error) wire.ExtractReply {
	msg := err.Error()
	return wire.ExtractReply{Error: &msg}
}

// NoValue is the extract reply of a read that found no value, saying why.
func NoValue(why string) wire.ExtractReply {
	return wire.ExtractReply{NoValue: &why}
}

// Within is what read returns, or late's error when expired fires first.
// read runs in a goroutine of its own, which hands its result to a
// buffered channel, so it ends when read does, waited on or not, and never
// keeps the process alive: the plugin exits once its main returns. Reads
// counts the goroutine from before it starts until it has handed its
// result over.
func Within[T any](expired <-chan time.Time, read func() (T, error), late func() error) (T, error) {
	type result struct {
		got T
		err error
	}
	done := make(chan result, 1)
	reads.add(1)
	go func() {
		defer reads.add(-1)
		got, err := read()
		done <- result{got, err}
	}()
	select {
	case r := <-done:
		return r.got, r.err
	case <-expired:
		var zero T
		return zero, late()
	}
}

// reads counts Within's reads that have started and not yet ended.
var reads counter

// counter is a count goroutines change and read under its lock.
type counter struct {
	mu sync.Mutex
	n  int
}

func (c *counter) add(d int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.n += d
}

func (c *counter) get() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.n
}

// Reads is how many reads Within started are still running, those it
// abandoned at their deadline included. A plugin's test waits until it is
// 0, so a read a test abandons does not parse on into the tests after it.
func Reads() int { return reads.get() }

// Reply is the extract reply to a read of files that returned values or
// err: err's message, why there is no value when files hold some and the
// read found none, or the values. A request with no files is answered with
// no values, not with no value. nothing says why, and runs only then.
func Reply(values []wire.Value, err error, files []wire.File, nothing func() string) wire.ExtractReply {
	switch {
	case err != nil:
		return Failed(err)
	case len(values) == 0 && len(files) > 0:
		return NoValue(nothing())
	}
	return wire.ExtractReply{Values: values}
}

// Late is the error of files, as what names them, that a plugin parsed
// for longer than its own deadline, which it keeps below errata's 30 s
// for an extract (wire.ExtractTimeout) so it still answers before errata
// kills it.
func Late(what string, deadline time.Duration) error {
	return fmt.Errorf("%s: not read within %s, the plugin's own deadline, which it keeps below errata's 30 s so it can still answer; parsing takes longer on a slower or busier machine, so a file near this deadline can pass it on one machine and not on another", what, deadline)
}

// FilesText names files in a message: the one file's path, or how many.
func FilesText(files []wire.File) string {
	if len(files) == 1 {
		return files[0].Path
	}
	return "the " + strconv.Itoa(len(files)) + " files"
}
