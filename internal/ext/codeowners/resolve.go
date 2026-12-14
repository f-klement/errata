package codeowners

import (
	"fmt"
	"strings"

	"github.com/f-klement/errata/internal/plugin/wire"
)

// owner is one owner a rule gives a path: its text as the file writes it,
// its line, and the GitLab section it is owner in when keyed, which
// GitHub's rules and GitLab's default section are not.
type owner struct {
	text    string
	line    int
	section string
	keyed   bool
}

// resolve is the reply to an extract of files: the owners s's forge
// assigns s.path, an error when the file does not show them, or no value,
// saying why, when the forge assigns the path no owner.
func (s spec) resolve(files []wire.File, maxBytes int64) wire.ExtractReply {
	f, ok := s.find(files)
	if !ok {
		return noValue(fmt.Sprintf("there is no CODEOWNERS file at %s, so %s assigns %s no owner", strings.Join(s.forge.locations, ", "), s.forge.title, s.path))
	}
	m := &matcher{budget: maxBytes * matchCost}
	var owners []owner
	var why string
	var err error
	if s.forge.name == github.name {
		owners, why, err = s.github(f, m)
	} else {
		owners, why, err = s.gitlab(f, m)
	}
	if err == nil && m.spent() {
		err = fmt.Errorf("matching the rules of %s against %s passes %d steps for each byte of max_bytes; raise max_bytes", f.Path, s.path, matchCost)
	}
	if err != nil {
		msg := err.Error()
		return wire.ExtractReply{Error: &msg}
	}
	if len(owners) == 0 {
		return noValue(why)
	}
	return wire.ExtractReply{Values: values(f.Path, owners)}
}

// values are owners as values of file, each at its line, with its section
// as its key when it has one.
func values(file string, owners []owner) []wire.Value {
	out := make([]wire.Value, len(owners))
	for i, o := range owners {
		out[i] = wire.Value{Text: &o.text, File: file, Line: o.line}
		if o.keyed {
			out[i].Key = &o.section
		}
	}
	return out
}

// noValue is a reply of no value that says why.
func noValue(why string) wire.ExtractReply { return wire.ExtractReply{NoValue: &why} }
