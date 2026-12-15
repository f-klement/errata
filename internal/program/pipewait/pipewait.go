// Package pipewait starts a program with pipes of its own for stdin, stdout
// and stderr, and waits for it and for the end of its output. It is the
// wait every program errata and its plugins start goes through:
// internal/program's Run and the bare metal plugin's ssh. It imports only
// the standard library and golang.org/x/sys, opens no file by name and
// uses no network, so the bare metal plugin, held to an allow list of
// imports (ADR 0023), can link it.
//
// exec ends a run whose copy of the output has not finished WaitDelay
// after the program's exit with exec.ErrWaitDelay, whether a process still
// holds the output or the caller alone was late to read its end. On a
// loaded node the caller was late, and a program that exited 0 read as a
// failure. Run asks the kernel instead whether a process still holds the
// output (await).
package pipewait

import (
	"errors"
	"io"
	"os"
	"os/exec"
	"time"
)

// Run starts cmd, feeds it stdin, copies its stdout and stderr into the two
// writers, and waits for it and for its output. cmd's Stdin, Stdout and
// Stderr are Run's to set, and cmd.WaitDelay should be 0: Run makes each
// stream a pipe, so exec starts no copy of its own and has no clock to
// race. Once the program has exited, each time every passes with an output
// still being read, Run asks whether a process holds it, and closes one
// that is held.
//
// Run returns Wait's error. For a program that exited 0 it returns
// exec.ErrWaitDelay when a process held its output open every past the
// exit, else the error of each writer that failed, stdout's before
// stderr's, as exec's Wait did. A writer fails to stop the copy, as a bound
// that stops the program does, and a program that exited 0 before the
// copy read past the bound has not ended whole. A nil stdin is the null
// device.
func Run(cmd *exec.Cmd, stdin []byte, every time.Duration, stdout, stderr io.Writer) error {
	p, err := openPipes(cmd, stdin != nil)
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		p.closeAll()
		return err
	}
	fed := p.start(stdin, stdout, stderr)
	err = cmd.Wait()
	held := await(p.outs, every)
	// A program that exited without reading all of stdin leaves the feed
	// blocked on a full pipe that a child it left may still hold open.
	_ = p.in.Close()
	<-fed
	switch {
	case err != nil:
		return err
	case held:
		return exec.ErrWaitDelay
	}
	return errors.Join(p.outs[0].err, p.outs[1].err)
}

// pipes are a run's streams: in, Run's end of stdin, which is nil with
// no stdin; outs, Run's ends of stdout and stderr in that order; and
// theirs, the program's ends, which Run closes once the program holds
// them, so each output ends when the last process holding it lets go.
type pipes struct {
	in     *os.File
	outs   []*output
	theirs []*os.File
}

// openPipes makes cmd's streams pipes, stdin among them when it has one.
func openPipes(cmd *exec.Cmd, stdin bool) (*pipes, error) {
	p := &pipes{}
	if stdin {
		r, w, err := os.Pipe()
		if err != nil {
			return nil, err
		}
		cmd.Stdin, p.in = r, w
		p.theirs = append(p.theirs, r)
	}
	for _, stream := range []*io.Writer{&cmd.Stdout, &cmd.Stderr} {
		r, w, err := os.Pipe()
		if err != nil {
			p.closeAll()
			return nil, err
		}
		*stream = w
		p.outs = append(p.outs, &output{r: r, done: make(chan struct{})})
		p.theirs = append(p.theirs, w)
	}
	return p, nil
}

// start closes the program's ends in this process, starts the copy of each
// output into its writer, and feeds stdin from a goroutine, so a program
// that writes before it has read all of it is never stuck on a full pipe.
// The channel it returns is closed once the feed has ended.
func (p *pipes) start(stdin []byte, stdout, stderr io.Writer) <-chan struct{} {
	for _, f := range p.theirs {
		_ = f.Close()
	}
	go p.outs[0].copy(stdout)
	go p.outs[1].copy(stderr)
	fed := make(chan struct{})
	go func() {
		defer close(fed)
		if p.in != nil {
			// A program that exits before it reads all of stdin fails
			// the write, which is no failure of the run, as with exec.
			_, _ = p.in.Write(stdin)
			_ = p.in.Close()
		}
	}()
	return fed
}

// closeAll closes every end, for a run that never started.
func (p *pipes) closeAll() {
	_ = p.in.Close()
	for _, o := range p.outs {
		_ = o.r.Close()
	}
	for _, f := range p.theirs {
		_ = f.Close()
	}
}

// output is Run's end of one of the program's output streams; done,
// closed once copy has stopped reading it; and err, the error that
// stopped the copy, read only once done is closed.
type output struct {
	r    *os.File
	done chan struct{}
	err  error
}

// copy reads the stream into w until it ends, w fails, as a bound that
// stops the program fails, or await closes it for a process that holds
// it, and keeps the error that stopped it.
func (o *output) copy(w io.Writer) {
	defer close(o.done)
	_, o.err = io.Copy(w, o.r)
	_ = o.r.Close()
}

// await waits for each output's copy to stop, and reports whether a
// process held an output open past the program's exit. Each time every
// passes with a copy still reading, it asks the kernel whether a process
// holds each output's pipe open for writing (writerHolds), and closes one
// that is held, which ends its copy with what it had read. An output no
// process holds has ended, and its copy reads it to its end whatever the
// clock says: on a loaded node this process may come to the end more than
// every after the exit, and that is no held output.
func await(outs []*output, every time.Duration) bool {
	held := false
	for _, o := range outs {
		for !o.ended(every) {
			held = closeHeld(outs) || held
		}
	}
	return held
}

// closeHeld closes each output still being read that a process holds open
// for writing, and reports whether there was one.
func closeHeld(outs []*output) bool {
	held := false
	for _, o := range outs {
		if !o.ended(0) && writerHolds(o.r) {
			held = true
			_ = o.r.Close()
		}
	}
	return held
}

// ended reports whether o's copy stopped within d. A copy already stopped
// has ended even for a d of 0, whose timer is as ready as done.
func (o *output) ended(d time.Duration) bool {
	select {
	case <-o.done:
		return true
	default:
	}
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-o.done:
		return true
	case <-timer.C:
		return false
	}
}
