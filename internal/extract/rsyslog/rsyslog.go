// Package rsyslog is the rsyslog extractor: the actions, inputs and
// modules an rsyslog config loads, read as rsyslogd reads the config,
// its legacy selector lines, $ directives and RainerScript alike, with
// the files its includes name read in place, in rsyslogd's order.
package rsyslog

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/f-klement/errata/internal/check"
	"github.com/f-klement/errata/internal/extract/core"
)

// Spec returns the actions, inputs or modules of one module that an
// rsyslog config loads, each at its file and line. File names the config
// rsyslogd reads, such as rsyslog.conf, whose includes errata follows
// inside the repository; Files names a set of files: a file of the set
// named rsyslog.conf is read as File, and the others only where its
// includes reach them, and a set without one is read in the order one
// include of a glob reads it.
//
// Exactly one of Action, Input and Module names a module: Action an
// output module, such as omfwd, of whose actions each is returned with the
// conditions it runs under, as written; Input an input module, such as
// imudp, of whose input() objects each is returned; Module a module, of
// whose loads each is returned. Param returns the value of one parameter of
// each, an element of an array each a value of its own; As record returns
// a record of each instead, its parameters under params.
type Spec struct {
	core.Where
	Action string `json:"action,omitempty"`
	Input  string `json:"input,omitempty"`
	Module string `json:"module,omitempty"`
	Param  string `json:"param,omitempty"`
	As     string `json:"as,omitempty"`
}

// Kind is the rsyslog kind, which a rule writes under the key rsyslog.
var Kind = core.Kind[Spec]{Key: "rsyslog", Place: Place, Resolve: Resolve, Describe: Describe}

// The fields of a record: an action's carry the conditions it runs under,
// an input's and a module's their parameters alone.
var (
	ActionFields = []string{"condition", "params"}
	ObjectFields = []string{"params"}
)

// Place is s with only what decides where it reads: the file or files as
// core.PlaceFiles writes them, no max_bytes, and the parameter in lower
// case, as rsyslogd compares it.
func Place(s Spec) Spec {
	s.Where = s.Place()
	s.Param = strings.ToLower(s.Param)
	return s
}

// Resolve is s with its max_bytes written out, for errata list.
func Resolve(s Spec) Spec {
	s.Where = s.Resolved()
	return s
}

// Describe is what s's extractor returns: flat values, or records under as:
// record. A value from a backtick is not literal.
func Describe(s Spec) check.Description {
	d := check.Description{Label: "rsyslog", NotLiteral: true}
	if s.As != "record" {
		return d
	}
	d.Shape = check.ShapeRecord
	d.Fields = slices.Clone(ObjectFields)
	if s.Action != "" {
		d.Fields = slices.Clone(ActionFields)
	}
	return d
}

// Build checks s and returns its extractor.
func Build(s Spec) (check.Extractor, error) {
	x := extractor{param: strings.ToLower(s.Param), record: s.As == "record"}
	if err := x.where(s); err != nil {
		return nil, err
	}
	if err := x.selector(s); err != nil {
		return nil, err
	}
	return x, nil
}

// where sets what x reads from s: one file, or the files of files:.
func (x *extractor) where(s Spec) error {
	var err error
	switch {
	case s.File != "" && s.Files != nil:
		return errors.New("rsyslog: file and files are both set; write file for the config rsyslogd reads, or files for a set of its files")
	case s.Files != nil && len(s.Files) == 0:
		return errors.New("rsyslog: files lists no entry; name a file or a glob, or write file: for one file")
	case s.Files != nil:
		x.files, err = core.CheckFiles(Kind.Key, s.Files, s.MaxBytes)
		x.limit = core.MaxBytes(s.MaxBytes)
		return err
	}
	x.Source, err = core.CheckSource(Kind.Key, s.File, s.MaxBytes)
	x.limit = x.Limit
	return err
}

// selector sets what x returns, and refuses a spec that names no module
// or more than one, a module errata does not read, a parameter that
// module's objects do not take, and both or neither of param and as:
// record.
func (x *extractor) selector(s Spec) error {
	set := slices.DeleteFunc([]picked{{"action", s.Action}, {"input", s.Input}, {"module", s.Module}}, picked.none)
	if len(set) != 1 {
		return errors.New("rsyslog: set one of action, input and module, such as action: omfwd or input: imudp")
	}
	x.kind, x.module = set[0].kind, set[0].module
	m, ok := modules[x.module]
	if !ok || m.input != (x.kind == "input") && x.kind != "module" {
		return fmt.Errorf("rsyslog: %s %s is not one errata reads; write one of %s", x.kind, core.Quote(x.module), strings.Join(readable(x.kind), ", "))
	}
	return x.checkParam(s, m)
}

// picked is one of the spec's action, input and module keys and the
// module it names.
type picked struct{ kind, module string }

// none reports a key the spec leaves out.
func (p picked) none() bool { return p.module == "" }

// readable are the modules errata reads for kind, sorted.
func readable(kind string) []string {
	var out []string
	for n, m := range modules {
		if kind == "module" || m.input == (kind == "input") {
			out = append(out, n)
		}
	}
	slices.Sort(out)
	return out
}

// checkParam refuses both or neither of param and as: record, an as
// other than record, and a param the module's objects do not take.
func (x *extractor) checkParam(s Spec, m module) error {
	switch {
	case s.As != "" && s.As != "record":
		return fmt.Errorf("rsyslog: as %s is not one errata reads; write record, or leave the key out", core.Quote(s.As))
	case (s.Param == "") == (s.As == ""):
		return errors.New("rsyslog: write param: for one parameter's values, such as param: target, or as: record for a record of each")
	case s.Param == "":
		return nil
	}
	tables := map[string][][]pdesc{"action": {m.inst, actionParams}, "input": {m.inst}, "module": {m.mod}}[x.kind]
	var names []string
	for _, t := range tables {
		for _, d := range t {
			if strings.EqualFold(d.name, s.Param) && d.name != "type" {
				return nil
			}
			names = append(names, strings.ToLower(d.name))
		}
	}
	slices.Sort(names)
	return fmt.Errorf("rsyslog: %s %s takes no parameter %s; it takes %s", x.kind, x.module, core.Quote(s.Param), strings.Join(slices.Compact(names), ", "))
}
