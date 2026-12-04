package xml

import (
	"testing"

	"github.com/f-klement/errata/internal/extract/extracttest"
)

// A path selects elements whose names start outside ASCII, one from each of
// four ranges of the production. The planted break is refusing every name
// that starts at or above 0xC0, which refuses each of these paths.
func TestXPathSelectsNamesOutsideASCII(t *testing.T) {
	root := extracttest.Repo(t, map[string]string{"f.xml": "<ÿ>\n<é>1</é>\n<ж>2</ж>\n<中>3</中>\n</ÿ>"})
	for path, want := range map[string]string{
		"/ÿ/é": "1@2",
		"/ÿ/ж": "2@3",
		"/ÿ/中": "3@4",
	} {
		if got := extracttest.Texts(mustRun(t, xmlSpec(path, nil), root)); got != want {
			t.Errorf("%s: got %q, want %q", path, got, want)
		}
	}
}
