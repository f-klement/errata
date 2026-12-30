package pyframework

import (
	"testing"

	"github.com/f-klement/errata/internal/extract/core"
)

// base and prod are Django's split settings: prod imports every name of
// base, then sets some again.
const (
	base = "import os\nimport environ\nenv = environ.Env()\nDEBUG = True\nALLOWED_HOSTS = []\nINSTALLED_APPS = ['a']\n" +
		"DATABASES = {'default': {'ENGINE': 'pg', 'PORT': os.environ.get('DB_PORT', '5432'), 'HOST': os.getenv('DB_HOST')}}\n" +
		"SECRET_KEY = env('SECRET_KEY')\nTIME_ZONE = env.str('TZ', default='UTC')\nUSE_X = env.bool('USE_X', default=False)\nOTHER = env('O', default='$TZ')\n" +
		"CACHES = {'default': {'BACKEND': 'locmem'}}\n"
	prod = "from .base import *\n\nDEBUG = False\nALLOWED_HOSTS = ['prod']\nINSTALLED_APPS += ['b']\n"
)

// split is a spec of a setting of prod, with base and the package's
// __init__ as context.
func split(path string) string {
	return `{"framework":"django","path":"` + path + `","context":["s/__init__.py","s/base.py"]}`
}

// Django's settings are the settings module's names once its star imports
// run in order: a name set after the import wins, one changed after it is
// not literal, and an environment read gives its default while the
// variable is unset and a value not literal while it is set, naming the
// variable. Planted breaks: brought keeping the imported binding of a name
// changed after the import, which gave INSTALLED_APPS base's ['a'];
// resolved giving an environment read its default in both readings, which
// gave PORT 5432 alone.
func TestDjangoReadsSplitSettingsInImportOrder(t *testing.T) {
	fs := []string{"s/prod.py", prod, "s/__init__.py", "", "s/base.py", base}
	run(t, []expect{
		{split("DEBUG"), fs, []string{"s/prod.py:3=False"}},
		{split("ALLOWED_HOSTS[0]"), fs, []string{"s/prod.py:4=prod"}},
		{split("INSTALLED_APPS"), fs, []string{"s/prod.py:1=INSTALLED_APPS (not literal)"}},
		{split("DATABASES.default.ENGINE"), fs, []string{"s/base.py:7=pg"}},
		{split("DATABASES.default.PORT"), fs, []string{
			"s/base.py:7=5432 [while the environment does not set DB_PORT]",
			"s/base.py:7=os.environ.get('DB_PORT', '5432') (not literal) [while the environment sets DB_PORT]"}},
		{split("DATABASES.default.HOST"), fs, []string{
			"s/base.py:7=None [while the environment does not set DB_HOST]",
			"s/base.py:7=os.getenv('DB_HOST') (not literal) [while the environment sets DB_HOST]"}},
		{split("CACHES.default.BACKEND"), fs, []string{"s/base.py:12=locmem"}},
		{split("SECRET_KEY"), fs, []string{"s/base.py:8=env('SECRET_KEY') (not literal)"}},
		{split("TIME_ZONE"), fs, []string{
			"s/base.py:9=UTC [while the environment does not set TZ]",
			"s/base.py:9=env.str('TZ', default='UTC') (not literal) [while the environment sets TZ]"}},
		{split("USE_X"), fs, []string{
			"s/base.py:10=False [while the environment does not set USE_X]",
			"s/base.py:10=env.bool('USE_X', default=False) (not literal) [while the environment sets USE_X]"}},
		{split("OTHER"), fs, []string{"s/base.py:11=env('O', default='$TZ') (not literal)"}},
		{split("STATIC_URL"), fs, []string{"no value: s/prod.py sets no STATIC_URL, nor does a module it imports every name of, so Django takes its default from django.conf.global_settings"}},
		{`{"framework":"django","path":"DEBUG","context":["s/base.py"]}`, []string{"s/prod.py", "DEBUG = False\nfrom s.base import *\n", "s/base.py", "DEBUG = True\n"},
			[]string{"s/base.py:1=True"}},
		{`{"framework":"django","path":"DEBUG"}`, []string{"s/prod.py", "from os import getenv\nDEBUG = getenv('D', 'x')\n"}, []string{
			"s/prod.py:2=x [while the environment does not set D]",
			"s/prod.py:2=getenv('D', 'x') (not literal) [while the environment sets D]"}},
	})
}

// What errata cannot follow is an error or a value not literal, never a
// guess: a star import the entry does not send, a cycle, code that may set
// any name, a name a function declares global, an assignment under a
// condition, a star import inside a block, a name a star import may set
// again in code errata does not read, and a setting Django refuses.
// Planted breaks: lookup returning not found for a name an open namespace
// may set, which gave X no value; the rule for dynamic code and global
// statements dropped, which gave DEBUG 1.
func TestDjangoMarksWhatItCannotFollow(t *testing.T) {
	one := func(path, text string) expect {
		return expect{`{"framework":"django","path":"` + path + `"}`, []string{"s/prod.py", text}, nil}
	}
	cases := []expect{
		one("DEBUG", "from .base import *\n"),
		{`{"framework":"django","path":"DEBUG","context":["s/base.py"]}`, []string{"s/prod.py", "from .base import *\n", "s/base.py", "from .prod import *\nDEBUG = 1\n"}, nil},
		one("X", "DEBUG = 1\nglobals()['X'] = 2\n"),
		one("DEBUG", "DEBUG = 1\nglobals()['X'] = 2\n"),
		one("DEBUG", "DEBUG = 1\ndef f():\n    global DEBUG, Y\n    DEBUG = 2\n"),
		one("DEBUG", "if os.getenv('X'):\n    DEBUG = 2\nelse:\n    DEBUG = 1\n"),
		one("DEBUG", "DEBUG = 1\ntry:\n    from .local import *\nexcept ImportError:\n    pass\n"),
		one("ALLOWED_HOSTS", "ALLOWED_HOSTS = 'example.com'\n"),
		{`{"framework":"django","path":"X","context":["s/base.py"]}`, []string{"s/prod.py", "X = 1\nfrom .base import *\n", "s/base.py", "X, Y = 2, 3\n"}, nil},
	}
	want := [][]string{
		{"error: s/prod.py:1: s/prod.py imports every name of .base, and the entry sends no s/base.py or s/base/__init__.py; list it in the entry's files and in context"},
		{"error: s/prod.py imports every name of itself through s/prod.py -> s/base.py -> s/prod.py; Python stops on such a cycle with names missing"},
		{"error: s/prod.py calls globals, which may set any name, so errata cannot tell whether it sets X"},
		{"s/prod.py:1=DEBUG (not literal)"},
		{"s/prod.py:1=DEBUG (not literal)"},
		{"error: s/prod.py names DEBUG in code errata does not read as setting it at the top, such as an import, a list of names one assignment sets, or a block, so errata cannot tell whether it sets it"},
		{"s/prod.py:1=1 (not literal)"},
		{"error: s/prod.py:1: ALLOWED_HOSTS is example.com, and Django refuses to start unless ALLOWED_HOSTS is a list or a tuple"},
		{"s/prod.py:1=X (not literal)"},
	}
	for i := range cases {
		cases[i].want = want[i]
	}
	run(t, cases)
}

// truthy reads a literal as Python's bool() reads it: an empty container,
// None, a zero, False and "" are false, and a string is true whatever its
// text. Planted break: truthy reading the text False as false whatever
// its type, which read the string 'False' as false.
func TestTruthyReadsALiteralAsPythonDoes(t *testing.T) {
	cases := []struct {
		n    core.Node
		want bool
	}{
		{core.Node{Shape: core.Sequence}, false},
		{core.Node{Shape: core.Sequence, Items: []*core.Node{{}}}, true},
		{core.Node{Shape: core.Mapping, Keys: []string{"a"}}, true},
		{core.Node{Shape: core.Scalar, Type: core.TypeNull, Text: "None"}, false},
		{core.Node{Shape: core.Scalar, Type: core.TypeNumber, Text: "0.0"}, false},
		{core.Node{Shape: core.Scalar, Type: core.TypeNumber, Text: "0x1"}, true},
		{core.Node{Shape: core.Scalar, Type: core.TypeBool, Text: "False"}, false},
		{core.Node{Shape: core.Scalar, Type: core.TypeBool, Text: "True"}, true},
		{core.Node{Shape: core.Scalar, Type: core.TypeString, Text: ""}, false},
		{core.Node{Shape: core.Scalar, Type: core.TypeString, Text: "False"}, true},
	}
	for _, c := range cases {
		if got := truthy(&c.n); got != c.want {
			t.Errorf("truthy(%+v) = %v, want %v", c.n, got, c.want)
		}
	}
}
