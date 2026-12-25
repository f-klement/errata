package helmfilestate

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
	"unicode"
)

// Helmfile's checks of a state file's text before it parses it, ported
// from pkg/policy of Helmfile v1.9.0. Each one fails the load: both return
// "strict" with their error. They read lines, not YAML, so a line of a
// block scalar that looks like a top key counts, as it counts to Helmfile.
// A .gotmpl state is checked before it is rendered, as Helmfile checks it.

var (
	// topKeyLine is a line that starts with a top key, as Helmfile finds
	// one: ASCII letters and a colon at the line's start.
	topKeyLine = regexp.MustCompile(`^[a-zA-Z]+:`)
	// separatorLine is a separator as the check of environments beside
	// releases reads one, which is not quite where load splits parts.
	separatorLine = regexp.MustCompile(`^--- *$`)
	// keyOrder ranks the keys that must come in order: bases and
	// environments before releases.
	keyOrder = map[string]int{"bases": 0, "environments": 0, "releases": 1}
)

// errEnvironmentsWithReleases is Helmfile's refusal of environments and
// releases in one part.
var errEnvironmentsWithReleases = errors.New("environments and releases are in one part, which Helmfile refuses: put --- between them")

// CheckPolicy is the error of Helmfile's checks of text, the file's bytes
// with each CRLF read as LF: a file with no top key, one whose bases or
// environments come after its releases, and one with environments and
// releases in one part.
func CheckPolicy(text string) error {
	keys := topKeys(text, false)
	if len(keys) == 0 {
		return errors.New("the file has no top key, a line that starts with letters and a colon, and Helmfile refuses it")
	}
	rank := -1
	for _, k := range keys {
		r, ordered := keyOrder[k]
		if !ordered {
			continue
		}
		if r < rank {
			return fmt.Errorf("the top key %s comes after releases, which Helmfile refuses: it must come before", k)
		}
		rank = r
	}
	return checkEnvironmentsWithReleases(topKeys(text, true))
}

// checkEnvironmentsWithReleases refuses environments and releases with no
// separator between them, from keys, the top keys and separators in order.
func checkEnvironmentsWithReleases(keys []string) error {
	var seq []string
	seen := map[string]bool{}
	for _, k := range keys {
		switch {
		case k == "---":
			seq = append(seq, k)
		case (k == "environments" || k == "releases") && !seen[k]:
			seen[k] = true
			seq = append(seq, k)
		}
	}
	for i := 0; i+1 < len(seq); i++ {
		if seq[i] != "---" && seq[i+1] != "---" {
			return errEnvironmentsWithReleases
		}
	}
	return nil
}

// topKeys are the top keys of text's lines in order, as Helmfile's
// TopKeys finds them, with each separator as "---" when separators holds.
// A line is read without the white space at its end.
func topKeys(text string, separators bool) []string {
	var keys []string
	for line := range strings.SplitSeq(text, "\n") {
		line = strings.TrimRightFunc(line, unicode.IsSpace)
		if line == "" {
			continue
		}
		if separators && separatorLine.MatchString(line) {
			keys = append(keys, "---")
		}
		if topKeyLine.MatchString(line) {
			key, _, _ := strings.Cut(line, ":")
			keys = append(keys, key)
		}
	}
	return keys
}
