package gemspec

import (
	"slices"
	"strings"
)

// setter is what Gem::Specification's writer of an attribute does with the
// value assigned, in RubyGems 3.6.7's lib/rubygems/specification.rb.
type setter uint8

const (
	asIs              setter = iota // attr_accessor: keeps the value
	toS                             // description=: str.to_s, the string itself
	summarize                       // summary=: strips it and joins its lines
	toArray                         // files= and the like: Array(value)
	flatStrings                     // authors=: Array(value).flatten.grep(String)
	toVersion                       // version=: Gem::Version.create(value)
	toRequirement                   // required_rubygems_version=: Gem::Requirement.create(value)
	toRubyRequirement               // required_ruby_version=: Gem::Requirement.create(value), then a rewrite of four part versions
)

// attributes are the attributes the reader reads, each its writer.
var attributes = map[string]setter{
	"name": asIs, "email": asIs, "homepage": asIs, "bindir": asIs, "post_install_message": asIs,
	"description": toS, "summary": summarize, "version": toVersion,
	"required_ruby_version": toRubyRequirement, "required_rubygems_version": toRequirement,
	"authors": flatStrings, "licenses": toArray, "executables": toArray, "extensions": toArray,
	"extra_rdoc_files": toArray, "rdoc_options": toArray, "require_paths": toArray,
	"test_files": toArray, "requirements": toArray,
}

// singular is a writer that sets a list attribute: the attribute, and
// whether it wraps the value in a list, as author= does with
// self.authors = [o], or passes it on, as require_path= does with
// self.require_paths = Array(path).
type singular struct {
	plural string
	wraps  bool
}

// singulars are the writers that set a list attribute under another name.
var singulars = map[string]singular{
	"author": {"authors", true}, "license": {"licenses", true}, "executable": {"executables", true},
	"require_path": {"require_paths", false}, "test_file": {"test_files", true},
}

// mutable reports whether the value an attribute holds could change after
// the assignment the reader reads, through a call of its reader: a list, a
// requirement, or a string summary= built or that no freeze holds.
func mutable(set setter, frozen bool) bool {
	switch set {
	case toVersion:
		return false
	case asIs, toS:
		return !frozen
	default:
		return true
	}
}

// names is the attributes the reader reads, sorted, for a refusal.
func names() string {
	out := make([]string, 0, len(attributes))
	for n := range attributes {
		out = append(out, n)
	}
	slices.Sort(out)
	return strings.Join(out, ", ")
}
