package baremetal

import (
	"errors"
	"fmt"
	"strings"
)

// A module holds every fact of one subject a read may name, the key of
// the object that says what the read asks: its key and what it takes, as
// the refusal of an object naming none or two of them words it; set,
// whether an object names it; modifiers, the keys that say how to read it
// and mean nothing without it; parse, which reads and checks its value
// where the object's strict decode does not, and its modifiers' values;
// path, the path on the host it reads, or the one its reply goes under;
// kind, which says the command ssh sends and how its answer is read
// (Spec.asked); tool, the command of a tool read, and noTool for the rest;
// sudo, how it runs as root under sudo: true, if at all; document, the
// JSON document it replies, as a refusal of another reader names it, and
// noDocument where it replies none; and exists, the refusal of exists
// over it, nil where exists asks whether the thing it names is there.
//
// Each subject's module sits in the file that reads it. ParseSpec asks
// which subject an object names once (Spec.module), and every question
// after it is a fact of that module. A new subject is one new module and
// its line in subjects, with its key's field in Spec; a test holds every
// listed module to every fact (TestEveryModuleStatesEveryFact).
type module struct {
	key       string
	takes     string
	set       func(Spec) bool
	modifiers []modifier
	parse     func(*Spec) error
	path      func(Spec) (string, error)
	kind      func(Spec) kind
	tool      func(Spec) tool
	sudo      sudoWay
	document  func(Spec) document
	exists    func(Spec) error
}

// subjects are the modules of every subject a read may name, in the order
// the refusal of an object that names none or two lists them.
var subjects = []*module{
	&fileModule, &statModule, &globModule, &sysctlModule, &kernelModule, &unitModule, &packageModule,
	&nftablesModule, &sshdModule, &auditModule, &zfsModule, &zpoolModule, &ethtoolModule,
	&journalModule, &needrestartModule, &systemdModule, &fail2banModule, &ufwModule,
}

// A modifier is a key that says how to read its subject: key, the
// object's key, set, whether an object writes it, and what, what it means,
// as the refusal of an object that writes it without its subject's key
// says.
type modifier struct {
	key  string
	set  func(Spec) bool
	what string
}

// sudoWay is how a subject's read runs as root when the object says sudo:
// true (checkSudo) and, for a tool read, whether its command needs root
// without it (noRoot). It is the one place a module says either, so
// ParseSpec's refusal of sudo and toolMode read the same fact.
type sudoWay int

const (
	sudoNever  sudoWay = iota + 1 // it takes no sudo, and its refusal names file
	sudoCat                       // sudo -n -u root cat -- <file>
	sudoTool                      // a tool read whose command needs root: through sudo -n -u root, else as an ssh user who is root
	sudoOrSelf                    // a tool read whose command any user may run: as the ssh user, or through sudo -n -u root for a host that keeps it to root
	sudoNoRoot                    // a tool read whose command any user may run, as the ssh user, which refuses sudo by name
)

// noRoot reports whether a tool read of way w runs its command as the ssh
// user, whoever that is, where the object does not say sudo: true.
func (w sudoWay) noRoot() bool {
	return w == sudoOrSelf || w == sudoNoRoot
}

// document is the JSON document a subject replies: name, its key and
// value, and field, a path of json into it, as a refusal of a reader
// that would not read it names them. A document with no name is none.
type document struct {
	name, field string
}

// noDocument is document's for a subject whose reply is no JSON document
// of its own.
func noDocument(Spec) document { return document{} }

// parseNothing is parse's for a subject whose value and modifiers the
// object's strict decode and path check whole.
func parseNothing(*Spec) error { return nil }

// noTool is tool's for a subject that is no tool read, which no code asks
// for a tool.
func noTool(Spec) tool { return tool{} }

// noModifiers is modifiers' for a subject that takes none.
var noModifiers = []modifier{}

// always is kind's for a subject whose reads are all of kind k.
func always(k kind) func(Spec) kind { return func(Spec) kind { return k } }

// thereAlways is exists' for a subject whose read asks whether the thing
// it names is there without reading a file's bytes, which exists reads:
// stat, glob, unit, package, nftables, whose table nft lists or says is
// not there, and zfs, whose dataset zfs get reads or says is not there.
func thereAlways(Spec) error { return nil }

// asksStat is exists' for a read of a file's bytes, which exists would not
// read for whether the file is there: file, sysctl and a kernel file.
func asksStat(s Spec) error {
	return fmt.Errorf("exists asks whether a file is there, which stat asks without reading the file; write stat: %s, since a read of the file's bytes skips the rule when the ssh user may not read it, where exists says true", s.path)
}

// alwaysReplies is exists' for a tool read, whose tool toolOf is, that
// always replies what its command writes, which exists would read as true
// whatever it holds; reader is the reader its refusal names in exists'
// place.
func alwaysReplies(toolOf func(Spec) tool, reader string) func(Spec) error {
	return func(s Spec) error {
		t := toolOf(s)
		return fmt.Errorf("%s always replies what %s writes while it runs, which exists would read as true whatever it holds; read it with %s", t.key, t.line(), reader)
	}
}

// module is the module of the subject s names. ParseSpec takes an object
// that names exactly one; an s that names none, as a test's run may hold,
// reads as file, as a read with no key of its own would.
func (s Spec) module() *module {
	for _, m := range subjects {
		if m.set(s) {
			return m
		}
	}
	return &fileModule
}

// named is the one module s names, and an error that lists every subject
// where it names none or more than one.
func named(s Spec) (*module, error) {
	var found []*module
	for _, m := range subjects {
		if m.set(s) {
			found = append(found, m)
		}
	}
	if len(found) != 1 {
		return nil, errors.New("the object names exactly one of " + oneOf())
	}
	return found[0], nil
}

// oneOf lists every subject's key and what it takes, the last after and.
func oneOf() string {
	words := make([]string, len(subjects))
	for i, m := range subjects {
		words[i] = m.key + ", " + m.takes
	}
	words[len(words)-1] = "and " + words[len(words)-1]
	return strings.Join(words, ", ")
}

// checkModifiers refuses a key that says how to read another key, beside
// an object without that key: type without stat, contents without glob,
// and properties or user without unit.
func checkModifiers(s Spec) error {
	for _, m := range subjects {
		if m.set(s) {
			continue
		}
		for _, mod := range m.modifiers {
			if mod.set(s) {
				return fmt.Errorf("%s %s, and the object names no %s", mod.key, mod.what, m.key)
			}
		}
	}
	return nil
}
