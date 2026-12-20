package codeowners

import (
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/plugin/accepttest"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// docExample is the example CODEOWNERS of GitHub's About code owners,
// "Example of a CODEOWNERS file", its comments dropped, with the line each
// rule stands on there.
const docExample = `*       @global-owner1 @global-owner2
*.js    @js-owner #This is an inline comment.
*.go docs@example.com
*.txt @octo-org/octocats
/build/logs/ @doctocat
docs/* docs@example.com
apps/ @octocat
/docs/ @doctocat
/scripts/ @doctocat @octocat
**/logs @octocat
/apps/ @octocat
/apps/github
`

// Each comment of the documentation's example, as a path and the owners
// it says. Planted breaks: gitignoreMatch matching a directory through *
// alone, which gave docs/build-app/troubleshooting.md docs@example.com;
// parseGitHub reading the inline comment as owners; github taking the
// first matching rule.
func TestGitHubReadsTheDocumentationsExample(t *testing.T) {
	runCases(t, "github", ".github/CODEOWNERS", []readCase{
		{"the last matching pattern takes the most precedence", docExample, "src/main.c", []string{".github/CODEOWNERS:1=@global-owner1", ".github/CODEOWNERS:1=@global-owner2"}},
		{"a PR that only modifies JS files: only @js-owner; an inline comment", docExample, "web/app.js", []string{".github/CODEOWNERS:2=@js-owner"}},
		{"email addresses", docExample, "cmd/x.go", []string{".github/CODEOWNERS:3=docs@example.com"}},
		{"teams", docExample, "notes.txt", []string{".github/CODEOWNERS:4=@octo-org/octocats"}},
		{"docs/* matches docs/getting-started.md", docExample, "docs/getting-started.md", []string{".github/CODEOWNERS:8=@doctocat"}},
		{"apps/: any file in an apps directory anywhere", docExample, "src/apps/x.c", []string{".github/CODEOWNERS:7=@octocat"}},
		{"/scripts/: several owners", docExample, "scripts/deploy.sh", []string{".github/CODEOWNERS:9=@doctocat", ".github/CODEOWNERS:9=@octocat"}},
		{"**/logs: any file in a logs directory such as /deeply/nested/logs", docExample, "deeply/nested/logs/x.c", []string{".github/CODEOWNERS:10=@octocat"}},
		{"/apps/github with its owners left empty", docExample, "apps/github/x.rb", []string{"no value: GitHub assigns apps/github/x.rb no owner: .github/CODEOWNERS:12, the last rule that matches it, names none"}},
		{"/apps/ owns the rest of /apps", docExample, "apps/other/x.rb", []string{".github/CODEOWNERS:11=@octocat"}},
	})
	// "The docs/* pattern will match files like docs/getting-started.md
	// but not further nested files like docs/build-app/troubleshooting.md";
	// in the example /docs/ follows it, so docs/* stands alone here.
	runCases(t, "github", "CODEOWNERS", []readCase{
		{"/build/logs/: build/logs at the root and any of its subdirectories (later rules of the example match it too)", "/build/logs/ @doctocat\n", "build/logs/a/b.log", []string{"CODEOWNERS:1=@doctocat"}},
		{"docs/* does not match docs/build-app/troubleshooting.md", "* @all\ndocs/* @docs\n", "docs/build-app/troubleshooting.md", []string{"CODEOWNERS:1=@all"}},
		{"/apps/github @doctocat: the subdirectory has its own owner", "/apps/ @octocat\n/apps/github @doctocat\n", "apps/github/x", []string{"CODEOWNERS:2=@doctocat"}},
		{"paths are case sensitive", "/Docs/ @a\n", "docs/x.md", []string{"no value: GitHub assigns docs/x.md no owner: no rule of CODEOWNERS matches it"}},
		{"several owners of one pattern must be on the same line: the later line wins", "*.js @a\n*.js @b\n", "x.js", []string{"CODEOWNERS:2=@b"}},
		{"gitignore: a pattern with no / matches a file at any depth", "Makefile @m\n", "a/b/Makefile", []string{"CODEOWNERS:1=@m"}},
		{"gitignore: a / inside anchors at the root", "a/b @x\n", "c/a/b", []string{"no value: GitHub assigns c/a/b no owner: no rule of CODEOWNERS matches it"}},
		{"gitignore: a trailing /** matches everything inside", "/docs/** @x\n", "docs/a/b/c.md", []string{"CODEOWNERS:1=@x"}},
		{"gitignore: /**/ matches zero or more directories", "a/**/b @x\n", "a/b", []string{"CODEOWNERS:1=@x"}},
		{"gitignore: a / at the end matches a directory alone", "x/ @x\n", "a/x", []string{"no value: GitHub assigns a/x no owner: no rule of CODEOWNERS matches it"}},
		{"gitignore: ? is one character but /", "a?c @x\n", "abc", []string{"CODEOWNERS:1=@x"}},
	})
}

// GitHub reads the first of .github/CODEOWNERS, CODEOWNERS and
// docs/CODEOWNERS there is ("CODEOWNERS file location"), never GitLab's
// .gitlab/CODEOWNERS. Planted break: github's locations with the root
// before .github/.
func TestGitHubReadsTheFirstFileOfItsOrder(t *testing.T) {
	spec := specOf("github", "a")
	files := []wire.File{accepttest.File("docs/CODEOWNERS", "* @docs\n"), accepttest.File("CODEOWNERS", "* @root\n"), accepttest.File(".github/CODEOWNERS", "* @github\n"), accepttest.File(".gitlab/CODEOWNERS", "* @gitlab\n")}
	sameCells(t, ext.Extract(t, spec, files...), ".github/CODEOWNERS:1=@github")
	sameCells(t, ext.Extract(t, spec, files[:2]...), "CODEOWNERS:1=@root")
	sameCells(t, ext.Extract(t, spec, files[0]), "docs/CODEOWNERS:1=@docs")
	sameCells(t, ext.Extract(t, spec, files[3]), "no value: there is no CODEOWNERS file at .github/CODEOWNERS, CODEOWNERS, docs/CODEOWNERS, so GitHub assigns a no owner")
}

// A line whose reading the documentation leaves open makes the rule
// unknown where some reading of it could match the path after every later
// rule passed it, and is passed over where none could, or where a later
// rule decides. Planted breaks: matches passing a doubtful rule over
// unread, which gave src/x the earlier @a; readings leaving out the
// negated reading of !, which passed !docs/ over for docs/x; readings
// leaving out the part before a #; parseGitHub splitting at a blank a \
// escapes, which passed foo\ bar over for foo bar and gave @bob; escaped
// taking an even run of \ for an escape; ancestorMatch passing a
// directory's docs/*/ over.
func TestGitHubDoubtfulLines(t *testing.T) {
	unknown := func(line, pattern, path, why string) []string {
		return []string{"error: CODEOWNERS:" + line + ": the rule " + pattern + " may match " + path + ": " + why + "..."}
	}
	runCases(t, "github", "CODEOWNERS", []readCase{
		{"! does not negate", "* @a\n!docs/ @b\n", "docs/x", unknown("2", "!docs/", "docs/x", "a ! before a pattern")},
		{"! does not negate; a literal !x", "* @a\n!x @b\n", "!x", unknown("2", "!x", "!x", "a ! before a pattern")},
		{"[ ] does not make a range; as a range", "* @a\n[Ss]rc/ @b\n", "src/x", unknown("2", "[Ss]rc/", "src/x", "a [ or ]")},
		{"[ ] does not make a range; as characters", "* @a\n[x] @b\n", "[x]", unknown("2", "[x]", "[x]", "a [ or ]")},
		{"a GitLab section on GitHub that no reading matches", "* @a\n[Docs] @b\n", "src/x", []string{"CODEOWNERS:1=@a"}},
		{"\\ does not escape a #", "* @a\n\\#x @b\n", "#x", unknown("2", "\\#x", "#x", "a \\")},
		{"a # inside a pattern, read as a comment", "* @a\nsrc#x @b\n", "src/y", unknown("2", "src#x", "src/y", "a # inside a pattern")},
		{"braces", "* @a\n*.{js,ts} @b\n", "x.go", unknown("2", "*.{js,ts}", "x.go", "a brace")},
		{"/ alone", "* @a\n/ @b\n", "x", unknown("2", "/", "x", "a pattern of / alone")},
		{"an owner of no documented form", "* @a\nsrc/ team\n", "src/x", unknown("2", "src/", "src/x", "its owner team is no @username")},
		{"a doubtful line before the deciding rule does not count", "!src/ @b\nsrc/ @a\n", "src/x", []string{"CODEOWNERS:2=@a"}},
		{"a wildcard name that matches only a directory above the file", "*.d @a\n", "conf.d/x", unknown("1", "*.d", "conf.d/x", "its last name holds a wildcard")},
		{"a \\ before a blank keeps the blank in the pattern, as gitignore reads it", "* @bob\nfoo\\ bar @alice\n", "foo bar", unknown("2", "foo\\ bar", "foo bar", "a \\")},
		{"an escaped blank in a directory's pattern", "* @bob\n/foo\\ bar/ @alice\n", "foo bar/x.md", unknown("2", "/foo\\ bar/", "foo bar/x.md", "a \\")},
		{"an escaped blank in a pattern with no owners", "* @bob\nfoo\\ bar\n", "foo bar", unknown("2", "foo\\ bar", "foo bar", "a \\")},
		{"a trailing blank a \\ escapes stays", "* @bob\nfoo\\ \n", "foo ", unknown("2", "foo\\ ", "foo ", "a \\")},
		{"a \\ escaped by a \\ escapes no blank", "* @bob\nfoo\\\\ bar @alice\n", "foo bar", []string{"CODEOWNERS:1=@bob"}},
		{"a \\ escaped by a \\ ends an owner too", "* @bob\nsrc/ @x\\\\ @y\n", "src/z", unknown("2", "src/", "src/z", "its owner @x\\\\ is no @username")},
		{"an escaped blank at the start of a line", "* @bob\n\\ foo @a\n", " foo", unknown("2", "\\ foo", " foo", "a \\")},
		{"a lone \\ at the end of a line", "* @bob\nfoo\\\n", "foo", unknown("2", "foo\\", "foo", "a \\")},
		{"a */ that matches a directory above the file", "* @bob\ndocs/*/ @a\n", "docs/x/y", unknown("2", "docs/*/", "docs/x/y", "its last name holds a wildcard")},
	})
}

// GitHub does not load a CODEOWNERS of 3 MB or more, and the
// documentation does not say whether it reads the next location then, so
// such a file makes the rule unknown; a file under 3 MB is read. Planted
// break: githubMaxBytes at 3 MiB.
func TestGitHubDoesNotLoadAFileOf3MB(t *testing.T) {
	under := "* @a\n" + strings.Repeat("#", githubMaxBytes-6) + "\n"
	sameCells(t, ext.Extract(t, specOf("github", "x"), accepttest.File("CODEOWNERS", under)), "CODEOWNERS:1=@a")
	sameCells(t, ext.Extract(t, specOf("github", "x"), accepttest.File("CODEOWNERS", under+"#")), "error: CODEOWNERS is 3000000 bytes, more than the 2999999 GitHub reads whole")
}
