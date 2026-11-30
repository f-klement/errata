package cron

import (
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strconv"

	"github.com/f-klement/errata/internal/plugin/wire"
)

// The formats of a crontab file. A user crontab, which crontab -e edits,
// has five time fields and the command. The system crontab, /etc/crontab,
// and the files of /etc/cron.d have the user to run the command as between
// them. Nothing in a line tells the two apart, so the spec names the format.
const (
	formatUser   = "user"
	formatSystem = "system"
)

// spec is one entry of the cron kind: the file's format and, when it names
// one, the regular expression a job's command must match.
type spec struct {
	format  string
	command *regexp.Regexp
}

// rawSpec is a spec as a request carries it. A member left out is nil.
type rawSpec struct {
	Format  *string `json:"format"`
	Command *string `json:"command"`
}

// parseSpec reads a spec as a build or an extract request carries it, and
// refuses one errata should not have sent or the kind cannot read. wire's
// strict decode refuses a member the kind does not declare, one in another
// case, and one written twice.
func parseSpec(raw json.RawMessage) (spec, error) {
	var r rawSpec
	if err := wire.DecodeSpec(raw, &r); err != nil {
		return spec{}, err
	}
	if r.Format == nil {
		return spec{}, errors.New("format is required: user for a crontab crontab -e edits, system for /etc/crontab and the files of /etc/cron.d, which name a user before the command")
	}
	if *r.Format != formatUser && *r.Format != formatSystem {
		return spec{}, fmt.Errorf("format is %s; write user or system", strconv.Quote(*r.Format))
	}
	s := spec{format: *r.Format}
	if r.Command == nil {
		return s, nil
	}
	if *r.Command == "" {
		return spec{}, errors.New("command is empty; leave it out to read every job")
	}
	re, err := regexp.Compile(*r.Command)
	if err != nil {
		return spec{}, fmt.Errorf("command is no regular expression: %w", err)
	}
	s.command = re
	return s, nil
}

// system reports whether the spec reads the system format.
func (s spec) system() bool { return s.format == formatSystem }

// written is the spec as a build reply carries it: command only when it
// names one.
func (s spec) written() json.RawMessage {
	w := struct {
		Format  string `json:"format"`
		Command string `json:"command,omitempty"`
	}{Format: s.format}
	if s.command != nil {
		w.Command = s.command.String()
	}
	out, _ := json.Marshal(w)
	return out
}

// label is the kind as a message names it, with the format.
func (s spec) label() string {
	return "cron, " + s.format + " crontab"
}

// selects reports whether the spec selects a job whose command reads as
// any of commands: every job, when the spec names no command.
func (s spec) selects(commands ...string) bool {
	if s.command == nil {
		return true
	}
	for _, c := range commands {
		if s.command.MatchString(c) {
			return true
		}
	}
	return false
}

// noJob is why the spec found no value in files: no job runs a command
// its regular expression matches.
func (s spec) noJob(files []wire.File) string {
	in := "the " + strconv.Itoa(len(files)) + " files"
	if len(files) == 1 {
		in = files[0].Path
	}
	return "no job of " + in + " runs a command matching " + strconv.Quote(s.command.String())
}
