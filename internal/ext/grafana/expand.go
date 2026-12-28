package grafana

import (
	"regexp"
	"strings"
)

// expand is the text Grafana makes of s, a string of a provisioning file it
// expands, and whether s alone decides it. Grafana splits s at each $$,
// expands $__env{}, $__file{} and $__vault{} and then $NAME and ${NAME} as
// Go's os.ExpandEnv does in each part, and joins the parts with $. So $$ is
// a $, and a $ the expansion leaves as written is one at the end of a part
// or before a byte that starts no name: not {, a letter, a digit, _ or one
// of os.Expand's special names *#$@!?-. Any other $ reads the environment
// or a file, or drops bytes, as ${} and an unclosed ${ do.
func expand(s string) (string, bool) {
	if !strings.Contains(s, "$") {
		return s, true
	}
	parts := strings.Split(s, "$$")
	for _, p := range parts {
		if !inert(p) {
			return s, false
		}
	}
	return strings.Join(parts, "$"), true
}

// inert reports whether os.ExpandEnv leaves every $ of p as written.
func inert(p string) bool {
	for i := strings.IndexByte(p, '$'); i >= 0; i = nextDollar(p, i) {
		if i+1 < len(p) && startsName(p[i+1]) {
			return false
		}
	}
	return true
}

// nextDollar is the place of the next $ of p after the one at i, or -1.
func nextDollar(p string, i int) int {
	j := strings.IndexByte(p[i+1:], '$')
	if j < 0 {
		return -1
	}
	return i + 1 + j
}

// startsName reports whether os.Expand reads b after a $ as the start of a
// name: {, an ASCII letter or digit, _, or a special name.
func startsName(b byte) bool {
	return b == '{' || b == '_' || 'a' <= b && b <= 'z' || 'A' <= b && b <= 'Z' || '0' <= b && b <= '9' || strings.IndexByte("*#$@!?-", b) >= 0
}

// variableRef matches a reference to a dashboard variable as Grafana's
// template service finds one: $name, [[name]] with a format, and ${name}
// with a field path and a format.
var variableRef = regexp.MustCompile(`\$(\w+)|\[\[(\w+?)(?::(\w+))?\]\]|\$\{(\w+)(?:\.([^:^\}]+))?(?::([^\}]+))?\}`)

// wholeRef is the name of the variable s refers to when s is one
// reference and nothing else, with no field path and no format, and "" when
// it is not.
func wholeRef(s string) string {
	m := variableRef.FindStringSubmatchIndex(s)
	if m == nil || m[0] != 0 || m[1] != len(s) || m[6] >= 0 || m[10] >= 0 || m[12] >= 0 {
		return ""
	}
	for _, g := range []int{2, 4, 8} {
		if m[g] >= 0 {
			return s[m[g]:m[g+1]]
		}
	}
	return ""
}

// refers reports whether s holds a reference to a dashboard variable.
func refers(s string) bool { return variableRef.MatchString(s) }
