package baremetal

import (
	"encoding/json"

	"github.com/f-klement/errata/internal/plugin/wire"
)

// A document that cannot give a field names it under unknown: stat's on a
// host whose stat takes no -c (bareStat), fail2ban's filter for Journal
// matches nothing splits for sure and for regular expressions whose
// numbering breaks (f2bFilter), and fail2ban's actions for names nothing
// splits for sure (f2bActions). Read with protocol 4, it leaves the field
// out, so a rule over it finds no value. Read with protocol 7
// (Spec.marks), it writes the field all the same, from what it has
// (markedStat, f2bFilter.unsure, f2bActions.unsure), and the reply marks
// it not literal, so a rule over it is unknown whatever allow_empty says
// (ADR 0043).

// unknownAt is where the document of s names its unknown fields, as
// RFC 6901 pointers to the objects that hold them, and none for a module
// whose document names none.
func unknownAt(s Spec) []string {
	switch {
	case s.Stat != "":
		return []string{""}
	case s.Fail2ban != nil && s.f2bAction == "":
		return []string{"/filter", "/actions"}
	}
	return nil
}

// notLiteral is the not_literal of a reply of protocol 7 holding files,
// s's documents: for each file whose document names fields under unknown,
// a pointer to each that the document writes.
func notLiteral(s Spec, files []wire.File) []wire.NotLiteral {
	var out []wire.NotLiteral
	for _, f := range files {
		var paths []string
		for _, at := range unknownAt(s) {
			paths = append(paths, unknownPaths(f.Data, at)...)
		}
		if len(paths) > 0 {
			out = append(out, wire.NotLiteral{File: f.Path, Paths: paths})
		}
	}
	return out
}

// unknownPaths are the pointers to the fields data, a document, names
// under unknown in the object at, each one the object holds.
func unknownPaths(data []byte, at string) []string {
	var doc map[string]json.RawMessage
	if json.Unmarshal(data, &doc) != nil {
		return nil
	}
	if at != "" {
		var inner map[string]json.RawMessage
		if json.Unmarshal(doc[at[1:]], &inner) != nil {
			return nil
		}
		doc = inner
	}
	var names []string
	if json.Unmarshal(doc["unknown"], &names) != nil {
		return nil
	}
	var out []string
	for _, n := range names {
		if _, ok := doc[n]; ok {
			out = append(out, at+"/"+n)
		}
	}
	return out
}
