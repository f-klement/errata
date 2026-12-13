// Package audit is the audit extractor: the watches, the syscall rules and
// the settings of Linux audit rules files, read as auditctl -R reads a
// file, with the files of a rules.d directory merged first as augenrules
// merges them.
package audit

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/f-klement/errata/internal/check"
	"github.com/f-klement/errata/internal/extract/core"
)

// Spec returns what audit rules files load into the kernel, each value at
// its file and line. File names one file; Files names the .rules files of
// a rules.d directory, which errata merges as augenrules does whatever the
// order written. A file in a directory named rules.d is merged as
// augenrules merges it alone; any other file is read as auditctl -R reads
// it, as audit.rules is.
//
// Rules names the rules to return: watch for each path a -w line watches,
// or with As record a record of its path, permissions and keys; syscall,
// with As record, for a record of each -a or -A line's list, action,
// fields, syscalls and keys. Option names a setting, such as e or b, and
// returns the value the files leave it at. Exactly one of Rules and Option
// is set.
type Spec struct {
	core.Where
	Rules  string `json:"rules,omitempty"`
	Option string `json:"option,omitempty"`
	As     string `json:"as,omitempty"`
}

// Kind is the audit kind, which a rule writes under the key audit.
var Kind = core.Kind[Spec]{Key: "audit", Place: Place, Resolve: Resolve, Describe: Describe}

// The fields of each record, in the order of a record's keys.
var (
	WatchFields   = []string{"key", "path", "perms"}
	SyscallFields = []string{"action", "fields", "key", "list", "syscalls"}
)

// options are the settings option: names, each as auditctl's option
// writes it without its dashes.
var options = []string{"b", "backlog_wait_time", "e", "f", "loginuid-immutable", "r"}

// Place is s with only what decides where it reads: the file or files as
// core.PlaceFiles writes them, no max_bytes.
func Place(s Spec) Spec {
	s.Where = s.Place()
	return s
}

// Resolve is s with its max_bytes written out, for errata list.
func Resolve(s Spec) Spec {
	s.Where = s.Resolved()
	return s
}

// Describe is what s's extractor returns: flat values, or records of
// WatchFields or SyscallFields under as: record. No value is not literal.
func Describe(s Spec) check.Description {
	d := check.Description{Label: "audit"}
	if s.As != "record" {
		return d
	}
	d.Shape = check.ShapeRecord
	switch s.Rules {
	case "watch":
		d.Fields = slices.Clone(WatchFields)
	case "syscall":
		d.Fields = slices.Clone(SyscallFields)
	}
	return d
}

// Build checks s and returns its extractor.
func Build(s Spec) (check.Extractor, error) {
	x := extractor{rules: s.Rules, option: s.Option, record: s.As == "record"}
	if err := x.where(s); err != nil {
		return nil, err
	}
	if err := checkSelector(s); err != nil {
		return nil, err
	}
	return x, nil
}

// where sets what x reads from s: one file, or the files of files:.
func (x *extractor) where(s Spec) error {
	var err error
	switch {
	case s.File != "" && s.Files != nil:
		return errors.New("audit: file and files are both set; write file for one file, or files for the .rules files of a rules.d directory")
	case s.Files != nil && len(s.Files) == 0:
		return errors.New("audit: files lists no entry; name a file or a glob, or write file: for one file")
	case s.Files != nil:
		x.files, err = core.CheckFiles(Kind.Key, s.Files, s.MaxBytes)
		x.limit = core.MaxBytes(s.MaxBytes)
		return err
	}
	x.Source, err = core.CheckSource(Kind.Key, s.File, s.MaxBytes)
	x.limit = x.Limit
	return err
}

// checkSelector refuses a spec that sets neither rules nor option, or
// both, a rules or an option errata does not read, and an as other than
// record or one the selection does not take.
func checkSelector(s Spec) error {
	switch {
	case s.Rules == "" && s.Option == "":
		return errors.New("audit: write rules: watch for the watched paths, rules: syscall with as: record for the syscall rules, or option: for a setting, such as e")
	case s.Rules != "" && s.Option != "":
		return errors.New("audit: set one of rules and option; write each as an extractor of its own")
	case s.As != "" && s.As != "record":
		return fmt.Errorf("audit: as %s is not one errata reads; write record, or leave the key out", core.Quote(s.As))
	case s.Option != "":
		return checkOption(s)
	}
	return checkRules(s)
}

// checkRules refuses a rules errata does not read, and syscall without
// as: record.
func checkRules(s Spec) error {
	switch {
	case s.Rules == "syscall" && s.As != "record":
		return errors.New("audit: a syscall rule has no one value; write as: record for a record of its list, action, fields, syscalls and key")
	case s.Rules != "watch" && s.Rules != "syscall":
		return fmt.Errorf("audit: rules %s is not one errata reads; write watch or syscall", core.Quote(s.Rules))
	}
	return nil
}

// checkOption refuses an option errata does not return, and as: record
// with one.
func checkOption(s Spec) error {
	if !slices.Contains(options, s.Option) {
		return fmt.Errorf("audit: option %s is not one errata reads; write one of %s, without its dashes", core.Quote(s.Option), strings.Join(options, ", "))
	}
	if s.As != "" {
		return errors.New("audit: an option has one value, so as: record is refused; leave as out")
	}
	return nil
}
