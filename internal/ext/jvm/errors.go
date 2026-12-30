package jvm

import (
	"errors"
	"regexp"
)

// lineAt is a reader's error that starts with the line it is about, as
// core.LineError and yaml.v3 write one.
var lineAt = regexp.MustCompile(`^(?:yaml: )?line ([0-9]+): `)

// fileError is err with the file's path before it, and before the line
// when err names one, as path:line: message.
func fileError(p string, err error) error {
	msg := err.Error()
	if m := lineAt.FindStringSubmatch(msg); m != nil {
		return errors.New(p + ":" + m[1] + ": " + msg[len(m[0]):])
	}
	return errors.New(p + ": " + msg)
}
