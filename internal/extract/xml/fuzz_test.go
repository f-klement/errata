package xml

import (
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/f-klement/errata/internal/check"
	"github.com/f-klement/errata/internal/extract/core"
	"github.com/f-klement/errata/internal/extract/core/xmlparse"
)

var fuzzNS = map[string]string{"m": "urn:m", "n": "urn:n"}

// printXPath writes p back in the subset's syntax, with the prefixes fuzzNS
// binds.
func printXPath(p xpath) string {
	prefixOf := map[string]string{xmlparse.Namespace: "xml"}
	for prefix, uri := range fuzzNS {
		prefixOf[uri] = prefix
	}
	name := func(n xname) string {
		switch {
		case n.any:
			return "*"
		case n.space == "":
			return n.local
		default:
			return prefixOf[n.space] + ":" + n.local
		}
	}
	var b strings.Builder
	for _, st := range p.steps {
		b.WriteString("/")
		if st.descendant {
			b.WriteString("/")
		}
		switch st.kind {
		case xAttribute:
			b.WriteString("@" + name(st.name))
		case xText:
			b.WriteString("text()")
		default:
			b.WriteString(name(st.name))
		}
		for _, pred := range st.preds {
			if pred.position > 0 {
				b.WriteString("[" + strconv.Itoa(pred.position) + "]")
				continue
			}
			var cs []string
			for _, c := range pred.compares {
				q := "'"
				if strings.Contains(c.lit, "'") {
					q = `"`
				}
				at := ""
				if c.attr {
					at = "@"
				}
				cs = append(cs, at+name(c.name)+"="+q+c.lit+q)
			}
			b.WriteString("[" + strings.Join(cs, " and ") + "]")
		}
	}
	return b.String()
}

// The refusal quotes the path as every refusal does, clipped when it is
// long, and then names a column.
var columnPrefix = regexp.MustCompile(`^: column (\d+): `)

// Whatever the path, Build refuses it with a message that names a column
// inside it, or parses it into steps that print back as a path that parses
// into the same steps.
func FuzzXPath(f *testing.F) {
	for _, s := range []string{
		"//m:dependency[m:artifactId='guava']/m:version", "/a/b[2]/@c", "//a//b[@x='1' and c=\"2\"][1]/text()",
		"/ a / * [ 1 ] / @ * ", "/a[last()]", "/child::a", "/a[b!='x']", "/a | /b", "a", "/a/..", "/a[0]", "/x:a",
		"/m:*", "/a[b='x' or c='y']", "/a/text()/b", "/a[b=1]", "/a[\"'\"='x']", "/xml:a/@xml:lang", "/a[b='é\t']",
	} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, path string) {
		_, err := Build(Spec{File: "f", Path: path, Namespaces: fuzzNS})
		if err != nil {
			msg := err.Error()
			if path == "" {
				return
			}
			rest, quoted := strings.CutPrefix(msg, "xml: path "+core.Quote(path))
			m := columnPrefix.FindStringSubmatch(rest)
			if !quoted || m == nil {
				t.Fatalf("%q: a message without a column: %s", path, msg)
			}
			if col, _ := strconv.Atoi(m[1]); col < 1 || col > utf8.RuneCountInString(path)+1 {
				t.Fatalf("%q: column %d of %d characters", path, col, utf8.RuneCountInString(path))
			}
			return
		}
		p, err := parseXPath(path, fuzzNS)
		if err != nil || p.text != path {
			t.Fatalf("%q: Build accepts, parseXPath %v", path, err)
		}
		printed := printXPath(p)
		again, err := parseXPath(printed, fuzzNS)
		if err != nil {
			t.Fatalf("%q prints as %q, which is refused: %v", path, printed, err)
		}
		if !reflect.DeepEqual(again.steps, p.steps) {
			t.Fatalf("%q prints as %q, which parses to other steps", path, printed)
		}
	})
}

// lineEnds writes each XML line end, CRLF, CR or LF, as one LF.
var lineEnds = strings.NewReplacer("\r\n", "\n", "\r", "\n")

// xmlLineCount is the number of lines of data as XML counts them.
func xmlLineCount(data []byte) int {
	return strings.Count(lineEnds.Replace(string(data)), "\n") + 1
}

// Whatever the file, the extractor returns values at lines inside it, no
// more than maxValues of them, or an error and no values. FuzzParse, in
// core/xmlparse, holds the parse to encoding/xml's Token.
func FuzzXML(f *testing.F) {
	f.Add([]byte(shop), "//item[@kind='tool']/name")
	f.Add([]byte(pom), "//m:dependency/m:version")
	f.Add([]byte("<a xmlns='urn:m' xmlns:n='urn:n'><n:b n:c='1' c='2'>x<![CDATA[y]]>z<!---->w</n:b><b xmlns=''/></a>"), "//n:b/text()")
	f.Add([]byte("\xef\xbb\xbf<?xml version='1.0' encoding='latin1'?>\r\n<a\r\n b = 'x'\r\n/>"), "/a/@b")
	f.Add([]byte("<!DOCTYPE a [<!ENTITY e 'x'>]><a>&e;&amp;&#x41;</a>"), "/a")
	f.Add([]byte("<a><a><a/></a><a/></a>"), "//a//a[1]")
	f.Add([]byte("<a>\n</b>"), "/a")
	f.Add([]byte("<a xmlns:n='urn:n' xmlns:m='urn:m'><n:b m:x='1'><n:b m:x='2'/></n:b></a>"), "//n:b//@m:x")
	f.Add([]byte(shop), "/shop/item[@kind='tool'][1]/name")
	f.Add([]byte(shop), "//item/@*[1]")
	f.Add([]byte(shop), "//@*[2]")
	f.Add([]byte("<a>x<a>y</a><b>1</b></a>"), "//a//text()")
	f.Fuzz(func(t *testing.T, data []byte, path string) {
		e, err := Build(Spec{File: "f", Path: path, Namespaces: fuzzNS})
		if err == nil {
			got, err := e.(fromData).FromData(data)
			switch {
			case err != nil && got != nil:
				t.Fatalf("values %v with error %v", got, err)
			case len(got) > core.MaxValues:
				t.Fatalf("%d values, over the limit", len(got))
			}
			count := xmlLineCount(data)
			for _, v := range got {
				if v.At.Line < 1 || v.At.Line > count || v.At.File != "f" {
					t.Fatalf("value %q at %s:%d of %d lines", v.Text, v.At.File, v.At.Line, count)
				}
			}
		}
	})
}

// fromData is what every extractor runs on the bytes of its file.
type fromData interface {
	FromData(data []byte) ([]check.Value, error)
}
