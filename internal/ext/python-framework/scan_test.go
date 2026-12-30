package pyframework

import (
	"strings"
	"testing"
	"unicode"

	"github.com/f-klement/errata/internal/extract/core"
)

// The reader takes every line of a kind, not the first: each from os
// import, each django-environ Env bound, each global statement, each app
// and each of its constructors. In the second line of each case lies what
// the framework reads, and oracle.py, run in a pod with the pinned Django
// 6.1.4, django-environ 0.14.0, Flask 3.1.3 and Celery 5.7.0, took the
// literal values the plugin claims: x, False, 1 and redis://b with the
// environment empty, and b for NAME, which g() sets again. Planted break:
// each of the five scans stopping at its first match.
func TestTheReaderTakesEveryLineOfAKind(t *testing.T) {
	django := `{"framework":"django","path":"DEBUG"}`
	run(t, []expect{
		{django, []string{"proj/settings.py", "from os import path\nfrom os import getenv\nDEBUG = getenv('DEBUG', 'x')\n"}, []string{
			"proj/settings.py:3=x [while the environment does not set DEBUG]",
			"proj/settings.py:3=getenv('DEBUG', 'x') (not literal) [while the environment sets DEBUG]"}},
		{django, []string{"proj/settings.py", "import environ\nenv = environ.Env()\nenv2 = environ.Env()\nDEBUG = env2.bool('DEBUG', default=False)\n"}, []string{
			"proj/settings.py:4=False [while the environment does not set DEBUG]",
			"proj/settings.py:4=env2.bool('DEBUG', default=False) (not literal) [while the environment sets DEBUG]"}},
		{`{"framework":"django","path":"NAME"}`, []string{"proj/settings.py", "NAME = 'a'\nDEBUG = True\n\ndef f():\n    global DEBUG\n    DEBUG = False\n\ndef g():\n    global NAME\n    NAME = 'b'\n\ng()\n"},
			[]string{"proj/settings.py:1=NAME (not literal)"}},
		{`{"framework":"flask","path":"K"}`, []string{"app/__init__.py", "from flask import Flask\na = Flask('a')\napp = Flask(__name__)\napp.config['K'] = 1\n"},
			[]string{"app/__init__.py:4=1"}},
		{`{"framework":"celery","path":"broker_url","context":["proj/__init__.py"]}`, []string{"proj/celery.py", "from celery import Celery\nother = Celery('o')\napp = Celery('proj', broker='redis://b')\n", "proj/__init__.py", ""}, []string{
			"proj/celery.py:3=redis://b [while the environment does not set CELERY_BROKER_URL]",
			"proj/celery.py:3=CELERY_BROKER_URL (not literal) [while the environment sets CELERY_BROKER_URL]"}},
	})
}

// A write in a function is the app's last only when no write in another
// function, or at the top, may come after it: a def on the file's first
// or second line is a scope of its own, and so is one whose body holds
// brackets that close at column 0. A block a function's write follows at
// its own depth does not rule the write. In each case oracle.py took a
// for K, which f() or setup() writes last; the plugin claims no other
// literal. Planted breaks: enclosing never reading the first line, the
// def's line taken one too low, a line at the write's own depth read as
// its header, and continuations counting a [ or a { as closing.
func TestAWriteInAFunctionKeepsItsScope(t *testing.T) {
	spec := `{"framework":"flask","path":"K"}`
	const fa = "from flask import Flask\n"
	again := "K set again by another write of app.config (not literal)"
	run(t, []expect{
		{spec, []string{"app/__init__.py", fa + "def f():\n    app.config['K'] = 'a'\napp = Flask(__name__)\napp.config['K'] = 'b'\nf()\n"},
			[]string{"app/__init__.py:5=" + again}},
		{spec, []string{"app/__init__.py", "def f():\n    app.config['K'] = 'a'\n" + fa + "app = Flask(__name__)\napp.config['K'] = 'b'\nf()\n"},
			[]string{"app/__init__.py:5=" + again}},
		{spec, []string{"app/__init__.py", fa + "app = Flask(__name__)\ndef setup():\n    if app.debug:\n        pass\n    app.config['K'] = 'a'\nsetup()\n"},
			[]string{"app/__init__.py:6=a"}},
		{spec, []string{"app/__init__.py", fa + "app = Flask(__name__)\ndef f():\n    x = {\n'a': 1}\n    y = [\n1]\n    app.config['K'] = 'a'\napp.config['K'] = 'b'\nf()\n"},
			[]string{"app/__init__.py:9=" + again}},
	})
}

// A value written over several lines stands at its own line, and a bracket
// that never closes is an error, as Python's SyntaxError, which oracle.py
// recorded: "'(' was never closed". oracle.py took 1 for B[0]. Planted
// breaks: piece's source a line off, and closing reading past the code.
func TestAWriteStandsAtItsLines(t *testing.T) {
	spec := func(path string) string { return `{"framework":"flask","path":"` + path + `"}` }
	const fa = "from flask import Flask\napp = Flask(__name__"
	run(t, []expect{
		{spec("B[0]"), []string{"app/__init__.py", fa + ")\napp.config.from_mapping(\n    B=[1,\n       2,\n       3,\n       4],\n)\n"}, []string{"app/__init__.py:4=1"}},
		{spec("K"), []string{"app/__init__.py", fa + "\n"}, []string{"error: app/__init__.py:2: a ( opens here and never closes"}},
	})
}

// A name byte is one Python's identifiers take in ASCII: a letter, a digit
// or _. Planted break: each bound of nameByte's ranges moved by one.
func TestNameBytesAreThoseOfPythonsNames(t *testing.T) {
	for c := range 0x80 {
		want := c == '_' || unicode.IsLetter(rune(c)) || unicode.IsDigit(rune(c))
		if got := nameByte(byte(c)); got != want {
			t.Errorf("nameByte(%q) = %v, want %v", rune(c), got, want)
		}
	}
}

// The resolver's parses build at most one node for every BytesPerNode
// bytes of max_bytes: text of exactly that many nodes is read, and one
// node over is refused. Planted breaks: the budget multiplied in place of
// divided, and spend refusing at the budget.
func TestTheNodeBudgetHoldsAtItsLimit(t *testing.T) {
	text := "A = [1, 2, {'b': (3, 4)}]\n"
	n := int64(core.LiteralFormat.CountNodes([]byte(text)))
	if err := newResolver(nil, n*core.LiteralFormat.BytesPerNode).spend("f.py", text); err != nil {
		t.Errorf("%d nodes at their budget: %v", n, err)
	}
	err := newResolver(nil, n*core.LiteralFormat.BytesPerNode-1).spend("f.py", text)
	if err == nil || !strings.Contains(err.Error(), "f.py: the files and the names their star imports bring in can hold more nodes") {
		t.Errorf("%d nodes one over their budget: %v", n, err)
	}
}
