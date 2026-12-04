package htmlparse

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/extract/core"
)

// pres is the text of each pre a scan of src gives, and whether a
// frameset took the page; in Markdown blocks when block is true.
func pres(src string, block bool) ([]string, bool) {
	s := NewScanner([]byte(src), 1<<30)
	if block {
		s.Blocks([]int{len(src)})
	}
	var out []string
	for s.Next() {
		if s.Kind() == Pre && s.InPre() {
			out = append(out, string(s.Bytes()))
		}
	}
	return out, s.Framed()
}

// A frameset takes a page while the frameset-ok flag holds, and then the
// scan gives nothing after it but comments; in a Markdown file's HTML
// block, inside a site's body, it never does. Before the body starts it
// takes the page whatever the flag, and text other than blanks clears the
// flag, NULs and blanks alone do not. The planted breaks: a <title> that
// starts the body, so that the template after it clears the flag in the
// body and the third row reads a; NULs counted as text, which reads the
// NUL row as a; the Markdown block left to take a frameset, which reads
// its row as nothing.
func TestFramesetTakesThePage(t *testing.T) {
	for _, row := range []struct {
		src    string
		block  bool
		pres   []string
		framed bool
	}{
		{"<frameset><pre>a", false, nil, true},
		{"<frameset><pre>a", true, []string{"a"}, false},
		{"<title>t</title><template></template><frameset><pre>a", false, nil, true},
		{"<template></template><div><frameset><pre>a", false, []string{"a"}, false},
		{"<div>\x00 <frameset><pre>a", false, nil, true},
		{"<div>\x00x<frameset><pre>a", false, []string{"a"}, false},
		{"<svg><![CDATA[ ]]></svg><frameset><pre>a", false, nil, true},
		{"<svg><![CDATA[c]]></svg><frameset><pre>a", false, []string{"a"}, false},
		{"<body><frameset><pre>a", false, []string{"a"}, false},
		{"<frameset><!--c--><pre>a", false, nil, true},
	} {
		got, framed := pres(string(core.LineFeeds([]byte(row.src))), row.block)
		if !slices.Equal(got, row.pres) || framed != row.framed {
			t.Errorf("%q, block %t: pres %q, framed %t; want %q, %t", row.src, row.block, got, framed, row.pres, row.framed)
		}
	}
}

// A comment after a frameset that took the page is the page's, as in a
// browser's tree; the frameset's own tags and text are not given.
func TestFramesetKeepsComments(t *testing.T) {
	s := NewScanner([]byte("<frameset>x<!--c--><frame></frameset>"), 1<<30)
	var kinds []Kind
	for s.Next() {
		kinds = append(kinds, s.Kind())
	}
	if !slices.Equal(kinds, []Kind{StartTag, Comment}) {
		t.Errorf("kinds %v, want the frameset's start tag and the comment", kinds)
	}
}

// Where a template in the head clears the flag, the standard ignores a
// frameset in the body and x/net, which sets the flag back at the body it
// implies, lets it take the page: the scan says so (StandardOnly), and in
// x/net's way reads as x/net. Before the body, both let it take the page.
// The planted break: x/net's flag never set back, which leaves the first
// row unmarked.
func TestFramesetXNetWay(t *testing.T) {
	for _, row := range []struct {
		src          string
		standardOnly bool
	}{
		{"<template></template><p><frameset><pre>a", true},
		{"<template></template><frameset><pre>a", false},
		{"<p>x<frameset><pre>a", false},
	} {
		s := NewScanner([]byte(row.src), 1<<30)
		for s.Next() {
		}
		x := NewScanner([]byte(row.src), 1<<30)
		x.FollowXNetAdoption()
		for x.Next() {
		}
		if s.StandardOnly() != row.standardOnly || row.standardOnly && (s.Framed() || !x.Framed()) {
			t.Errorf("%q: standard only %t, framed %t, in x/net's way %t", row.src, s.StandardOnly(), s.Framed(), x.Framed())
		}
	}
}

// A heading inside a heading, while the frameset-ok flag holds, is
// refused only once no frameset can take the page: at the token that
// clears the flag, which is not given, or at the end; the refusal is at
// the inner heading's start tag. A frameset that takes the page drops it,
// as a browser drops the body and the headings in it (train 16's fuzz
// find). The flag is the way's own: a template in the head clears the
// standard's alone. The planted breaks: the refusal never held, which
// refuses the first row; a frameset's taking the page left to keep it,
// which refuses the first row at the end; the flag's clearing left to the
// end, which gives the x of the third row; the standard's flag read in
// x/net's way, which refuses the last row.
func TestHeadingInsideHeadingWaitsForTheFrameset(t *testing.T) {
	for _, row := range []struct {
		src     string
		xnet    bool
		refused bool
		kinds   []Kind
	}{
		{"<h1><t><h2/><frameset>", false, false, []Kind{StartTag, StartTag, StartTag, StartTag}},
		{"<h1><t><h2/>", false, true, []Kind{StartTag, StartTag, StartTag}},
		{"<h1><t><h2>x<frameset>", false, true, []Kind{StartTag, StartTag, StartTag}},
		{"<h1><t><h2>\n<h3>", false, true, []Kind{StartTag, StartTag, StartTag, Text, StartTag}},
		{"<b><h1></b><frameset>", false, false, []Kind{StartTag, StartTag, EndTag, StartTag}},
		{"<b><h1></b> <frameset>", false, false, []Kind{StartTag, StartTag, EndTag, Text, StartTag}},
		{"<template></template><h1><t><h2><frameset>", false, true, []Kind{StartTag, StartTag}},
		{"<template></template><h1><t><h2><frameset>", true, false, []Kind{StartTag, StartTag, StartTag, StartTag}},
	} {
		s := NewScanner([]byte(row.src), 1<<30)
		s.Headings()
		if row.xnet {
			s.FollowXNetAdoption()
		}
		var kinds []Kind
		for s.Next() {
			kinds = append(kinds, s.Kind())
		}
		var err *NestError
		ok := errors.As(s.Err(), &err)
		if !slices.Equal(kinds, row.kinds) || ok != row.refused || ok && (err.At != strings.Index(row.src, "<h2") || err.Error() != nestedHeading) {
			t.Errorf("%q, x/net's way %t: kinds %v, refusal %v; want %v, refused %t at the <h2", row.src, row.xnet, kinds, s.Err(), row.kinds, row.refused)
		}
	}
}

// A refusal of the scan's own, such as the token limit, stands over a
// heading refusal held while a frameset may still take the page: the
// sixth token of <h1><t><h2><a><b><c> is over a limit of 5.
func TestABoundStandsOverTheHeldRefusal(t *testing.T) {
	s := NewScanner([]byte("<h1><t><h2><a><b><c>"), 5)
	s.Headings()
	for s.Next() {
	}
	var many *TooManyTokensError
	if !errors.As(s.Err(), &many) {
		t.Errorf("refusal %v, want the token limit's", s.Err())
	}
}

// A held refusal stands once an element of svg or math opens, and one
// that comes with such an element open is raised at once: a browser's
// nest, unlike errata's, may then read a frameset as foreign and keep the
// body (verify pass 2's find, the first three rows). A self closing svg
// opens nothing and ends no hold. The depth limit's refusal is never
// held: the svg it kept out keeps the frameset foreign in a browser. The
// planted breaks: the foreign check left out of settleHeld, which reads
// the first four rows as no refusal; the depth limit's refusal held,
// which reads the last as none.
func TestForeignContentEndsTheHold(t *testing.T) {
	deep := strings.Repeat("<div>", core.MaxDepth)
	for _, row := range []struct {
		src, at, refusal string
	}{
		{"<h1><t><h2><svg></t><frameset><pre>a</pre>", "<h2", nestedHeading},
		{"<h1><t><h2><math></t><frameset><pre>a</pre>", "<h2", nestedHeading},
		{"<h1><t><h2/><svg></t><frameset><pre>a</pre>", "<h2", nestedHeading},
		{"<h1><t><h2><svg></svg><frameset>", "<h2", nestedHeading},
		{"<h1><svg><foreignObject><t><h2><frameset>", "<h2", nestedHeading},
		{"<A><h1><svg></A><frAmeset>", "</A", "</a> ends a formatting element"},
		{"<h1><t><h2><svg/><frameset><pre>a</pre>", "", ""},
		{deep + "<svg><frameset></svg><pre>a</pre>", "<svg", tooDeep},
		{deep + "<math><frameset></math><table><td>a", "<math", tooDeep},
	} {
		s := NewScanner([]byte(row.src), 1<<30)
		s.Headings()
		for s.Next() {
		}
		var err *NestError
		ok := errors.As(s.Err(), &err)
		switch {
		case row.at == "" && s.Err() != nil:
			t.Errorf("%.40q: refusal %v, want none", row.src, s.Err())
		case row.at != "" && (!ok || err.At != strings.Index(row.src, row.at) || !strings.HasPrefix(err.Error(), row.refusal)):
			t.Errorf("%.40q: refusal %v, want %q at the %s", row.src, s.Err(), row.refusal, row.at)
		}
	}
}
