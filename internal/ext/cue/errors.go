package cue

import (
	"errors"
	"strconv"
	"strings"

	cueerrors "cuelang.org/go/cue/errors"
)

// maxErrors is the most of an evaluation's errors a reply names.
const maxErrors = 3

// brief is err as one line: each of CUE's errors it holds, up to
// maxErrors, after the file and line CUE gives it, which counts only line
// feeds as line ends.
func brief(err error) error {
	list := cueerrors.Errors(err)
	if len(list) == 0 {
		return err
	}
	var parts []string
	for i, e := range list {
		if i == maxErrors {
			parts = append(parts, "and "+strconv.Itoa(len(list)-i)+" more")
			break
		}
		msg := e.Error()
		if pos := e.Position(); pos.IsValid() {
			msg = pos.Filename() + ":" + strconv.Itoa(pos.Line()) + ": " + msg
		}
		parts = append(parts, msg)
	}
	return errors.New(strings.Join(parts, "; "))
}
