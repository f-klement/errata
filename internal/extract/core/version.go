package core

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/f-klement/errata/internal/check"
)

// Parsers are the YAML, JSON and TOML readers' parsers: a reader of version
// files parses a manifest with them, such as package.json or Cargo.toml,
// and the yaml, json and toml readers a document embedded in a string. The
// facade hands them the readers' own, since no reader imports another. YAML
// starts the count of the nodes aliases and merge keys add at its second
// argument and returns the count it ends at, as yaml.ParseNoted does.
// Noted is yaml.ParseNoted itself, which also calls note for each node
// with the tag the file wrote on it, and whether it is a plain scalar, and
// marks nothing under a tag of meaningful, the tags the reader gives a
// meaning: the github-actions reader reads with it for the env kind. NotedYAML11Bools
// is Noted taking, in a value tagged !!bool, the words YAML 1.1 and GitLab's
// loader, Psych, read as booleans, such as yes and On
// (yaml.ParseNotedBools): the gitlab-ci reader reads with it.
type Parsers struct {
	YAML             func([]byte, int) ([]*Node, int, error)
	JSON             func([]byte) (*Node, error)
	TOML             func([]byte) (*Node, error)
	Noted            func(data []byte, expanded int, note func(n *Node, tag string, plain bool), meaningful ...string) ([]*Node, int, error)
	NotedYAML11Bools func(data []byte, expanded int, note func(n *Node, tag string, plain bool), meaningful ...string) ([]*Node, int, error)
}

// CheckVersion refuses a version that is empty, or that holds a character
// a terminal or a viewer acts on rather than shows, which no version holds.
// line is where the version is, for the message.
func CheckVersion(line int, text string) error {
	if err := VersionError(text); err != nil {
		return LineError(line, "%s", err)
	}
	return nil
}

// VersionError is CheckVersion's refusal of text without a line, for a
// version no line of a file holds, such as a git tag's name.
func VersionError(text string) error {
	if text == "" {
		return errors.New("the version is empty")
	}
	if strings.ContainsFunc(text, actedOn) {
		return fmt.Errorf("the version %s holds a control character, a direction control, a line or paragraph separator or a byte that is not UTF-8, which no version holds", Quote(text))
	}
	return nil
}

// actedOn reports whether a terminal or a viewer acts on c rather than
// showing it (check.ActedOn), or c is the U+FFFD a byte that is not UTF-8
// decodes to.
func actedOn(c rune) bool {
	return check.ActedOn(c) || c == utf8.RuneError
}

// chartRelease is one release a Helm chart's version names: three numbers,
// with a v before them or not, and a pre-release after them as SemVer 2
// writes one, its numeric identifiers without a leading zero. Each of the
// three numbers has at most 19 digits: Masterminds parses them as uint64,
// and Helm refuses a version past it.
var chartRelease = regexp.MustCompile(`^v?(?:0|[1-9][0-9]{0,18})\.(?:0|[1-9][0-9]{0,18})\.(?:0|[1-9][0-9]{0,18})(?:-(?:0|[1-9][0-9]*|[0-9]*[A-Za-z-][0-9A-Za-z-]*)(?:\.(?:0|[1-9][0-9]*|[0-9]*[A-Za-z-][0-9A-Za-z-]*))*)?$`)

// ChartRelease reports whether v, a Helm chart's version as a file writes
// it where a range may stand, names one release (chartRelease).
// Masterminds semver, which Helm, Argo CD, Flux and kustomize's helm pull
// read such a version with, reads that text as a constraint that admits
// the release alone. It reads anything else, such as 1.2, ~1.2.0 or >=1.0,
// as a range resolved against a repository's index, in a syntax that is not
// errata's (~> 1.2 is below 1.3 there), so a reader marks it not literal.
// Masterminds compares no build, so text with a build after a + is
// read as one version, builds aside: 1.2.3+b admits 1.2.3+c too, and is
// not one release. Nor is a pre-release such as 01, which SemVer refuses.
// Nor is a number of 20 digits, though those up to 18446744073709551615
// fit a uint64 and Helm takes them: false there is the safe side.
func ChartRelease(v string) bool { return chartRelease.MatchString(v) }

// chartBuild is a build as Masterminds semver takes one after a +:
// identifiers of letters, digits and -, split by dots, a leading zero
// allowed.
var chartBuild = regexp.MustCompile(`^[0-9A-Za-z-]+(?:\.[0-9A-Za-z-]+)*$`)

// ChartVersion reports whether v, a chart's own version as its Chart.yaml
// writes it, names one release (ChartRelease), with a build after a + or
// not. Helm keeps a build in the chart's version as written, and refuses a
// version Masterminds does not parse, such as abc or 1.2.3+b+c.
func ChartVersion(v string) bool {
	release, build, ok := strings.Cut(v, "+")
	return ChartRelease(release) && (!ok || chartBuild.MatchString(build))
}

// ChartDependenciesInFile reports whether chart, the root of a
// Chart.yaml's first document, holds the dependencies Helm takes: it does
// when its apiVersion is the scalar v2. A nil chart gives false. Helm
// takes the dependencies of a chart of any other apiVersion, or of none,
// from its requirements.yaml when it has one, which errata does not read,
// so the versions such a Chart.yaml writes may not be the ones Helm takes:
// on false, a caller marks each dependency's version not literal.
func ChartDependenciesInFile(chart *Node) bool {
	v := chart.Member("apiVersion")
	return v != nil && v.Shape == Scalar && v.Text == "v2"
}
