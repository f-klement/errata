package groovylex

import (
	"bytes"
	"errors"
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/extract/core"
	"github.com/f-klement/errata/internal/extract/core/lineend"
)

// The lexer reads any file into tokens in file order, each inside the file
// and on the line its start is on, a string starting and ending with its
// delimiters, a code token of a ${ } inside its string, until the end or a
// refusal, and never panics, in both dialects.
func FuzzLexer(f *testing.F) {
	f.Add("plugins {\n  id 'java'\n}\nversion = '1.0'\ndependencies { implementation \"g:a:${v}\" }\n")
	f.Add("def x = '''a\n''' // c\ny = /d/ + $/e$/$\n")
	f.Add("a = \"${ \"${ '}' }\" }\" /* */ b = 'q\\'q'\n")
	f.Add("#!a\n#!b\nreturn /re/\n")
	f.Add("a = \"\"\"x\"\"\"\"\" + '''y'''''\n")
	f.Add("a = \"$1\" + \"\\q\" + '\\u00e9' + $/x$/$/$")
	f.Add("(a\n/ 2)\n[b\n/re/]\n")
	f.Add(strings.Repeat("a {", 1001))
	f.Add("a = " + strings.Repeat(`"${`, 501))
	f.Add("a = \"$a$b.c$d\"\r\nb = '\\\r\n'\r")
	f.Fuzz(func(t *testing.T, data string) {
		for _, d := range []Dialect{Groovy24, Groovy4} {
			checkTokens(t, []byte(data), d)
		}
	})
}

// codeSeen is a Watcher that holds each code token inside the string it is
// read in.
type codeSeen struct {
	t     *testing.T
	data  []byte
	open  []int
	inner []Token
}

func (c *codeSeen) EnterCode(off int) {
	if !bytes.HasPrefix(c.data[off:], []byte("${")) {
		c.t.Fatalf("EnterCode at %d, which holds no ${", off)
	}
	c.open = append(c.open, off)
}

func (c *codeSeen) CodeToken(tok Token) {
	if len(c.open) == 0 || tok.Start < c.open[len(c.open)-1] {
		c.t.Fatalf("code token %+v outside its ${ (%v)", tok, c.open)
	}
	c.inner = append(c.inner, tok)
}

func (c *codeSeen) LeaveCode(off int) {
	if len(c.open) == 0 || c.data[off] != '}' || off < c.open[len(c.open)-1] {
		c.t.Fatalf("LeaveCode at %d after %v", off, c.open)
	}
	c.open = c.open[:len(c.open)-1]
}

// checkTokens fails unless the lexer's tokens of data in dialect d come in
// file order, each inside the file and at the line its start is on, a
// string starting and ending with its delimiters, until the end or a
// refusal that names a line inside the file.
func checkTokens(t *testing.T, data []byte, d Dialect) {
	t.Helper()
	l := New(data, d, nil)
	seen := &codeSeen{t: t, data: data}
	l.Watch(seen)
	end := 0
	for {
		tok, err := l.Next()
		if err != nil {
			checkRefusal(t, data, err)
			return
		}
		checkToken(t, data, tok, end)
		for _, in := range seen.inner {
			if in.Start < tok.Start || in.End > tok.End {
				t.Fatalf("code token %+v outside its string %+v", in, tok)
			}
			checkToken(t, data, in, in.Start)
		}
		seen.inner = seen.inner[:0]
		if tok.Kind == EOF {
			if tok.Start != len(data) {
				t.Fatalf("end of file at %d of %d", tok.Start, len(data))
			}
			return
		}
		end = tok.End
	}
}

// checkToken fails unless tok, which starts at or after end, lies inside
// data at the line its start is on, and a string starts and ends with its
// delimiters.
func checkToken(t *testing.T, data []byte, tok Token, end int) {
	t.Helper()
	if tok.Start < end || tok.End < tok.Start || tok.End > len(data) {
		t.Fatalf("token %+v after offset %d, in %d bytes", tok, end, len(data))
	}
	if want := lineend.Line(data, tok.Start); tok.Line != want {
		t.Fatalf("token %+v at line %d, want %d", tok, tok.Line, want)
	}
	if tok.Kind == String {
		text := tok.Text(data)
		if !bytes.HasPrefix(text, []byte(tok.Quote.Open())) || !bytes.HasSuffix(text, []byte(tok.Quote.Close())) ||
			len(text) < len(tok.Quote.Open())+len(tok.Quote.Close()) {
			t.Fatalf("string %q of form %d", text, tok.Quote)
		}
	}
	if tok.Kind != EOF && tok.End == tok.Start {
		t.Fatalf("empty token %+v", tok)
	}
}

// checkRefusal fails unless err is an *Error or a *DepthError at a line of
// data.
func checkRefusal(t *testing.T, data []byte, err error) {
	t.Helper()
	line := 0
	if e, ok := errors.AsType[*Error](err); ok {
		line = e.Line
	} else if d, ok := errors.AsType[*DepthError](err); ok {
		line = d.Line
	} else {
		t.Fatalf("refusal %T %v", err, err)
	}
	if last := lineend.Line(data, len(data)); line < 1 || line > last {
		t.Fatalf("refusal at line %d of %d: %v", line, last, err)
	}
}

// The property the catalog asks of every extractor, held here for the
// lexer that the Gradle readers build on: every token's line lies inside
// its file, over files of each shape the lexer reads, in both dialects.
func TestEveryTokenLineLiesInsideItsFile(t *testing.T) {
	for _, src := range []string{
		"", "\n", "a", "a\r\n", "a\rb\r", "x = 1 // c", "/* a\n\n*/",
		"a = '''\n\n\n'''\n", "a = \"${\n b\n}\"\n", "#!x\n#!y", "a\\\n\\\nb",
		"a = $/\n$/$\n/$", "(a\n/\n2)", "a = \"\"\"\n\"\"\"\"\"",
	} {
		for _, d := range []Dialect{Groovy24, Groovy4} {
			checkTokens(t, []byte(src), d)
		}
	}
}

// The lexer's depth limit is core's, so a reader on it refuses the depth
// every reader does.
func TestMaxDepthIsCores(t *testing.T) {
	if MaxDepth != core.MaxDepth {
		t.Errorf("MaxDepth is %d, core's %d", MaxDepth, core.MaxDepth)
	}
}
