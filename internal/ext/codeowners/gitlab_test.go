package codeowners

import (
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/plugin/accepttest"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// A case of a forge's reading: what it cites, the CODEOWNERS text, the
// path, and the cells of the reply.
type readCase struct {
	cites, text, path string
	want              []string
}

// runCases extracts each case's path for forge from its text, sent as
// name, and fails a case whose cells are not its want. A want that ends
// with ... is a prefix of the one cell.
func runCases(t *testing.T, forge, name string, cases []readCase) {
	t.Helper()
	for _, c := range cases {
		got := cells(ext.Extract(t, specOf(forge, c.path), accepttest.File(name, c.text)))
		want := c.want
		if len(want) == 1 && strings.HasSuffix(want[0], "...") && len(got) == 1 {
			if !strings.HasPrefix(got[0], strings.TrimSuffix(want[0], "...")) {
				t.Errorf("%s: %s in\n%s\ngot  %q\nwant %q", c.cites, c.path, c.text, got, want)
			}
			continue
		}
		if strings.Join(got, "\n") != strings.Join(want, "\n") {
			t.Errorf("%s: %s in\n%s\ngot  %q\nwant %q", c.cites, c.path, c.text, got, want)
		}
	}
}

// The sections example of GitLab's reference.md ("Sections"): each
// section gives the path the owners of its last matching entry, and the
// rules before the first header are a section of their own. Planted
// breaks: gitlab reading the last section alone, which lost @admin; match
// taking the first matching entry of a section, which gave
// internal/README.md @user1 and @user2.
func TestGitLabSectionsEachGiveTheirLastMatch(t *testing.T) {
	text := "* @admin\n\n[README Owners]\nREADME.md @user1 @user2\ninternal/README.md @user4\n\n[README other owners]\nREADME.md @user3\n"
	runCases(t, "gitlab", "CODEOWNERS", []readCase{
		{"reference.md, Sections", text, "README.md", []string{"CODEOWNERS:1=@admin", "CODEOWNERS:4=@user1 [README Owners]", "CODEOWNERS:4=@user2 [README Owners]", "CODEOWNERS:8=@user3 [README other owners]"}},
		{"reference.md, Sections", text, "internal/README.md", []string{"CODEOWNERS:1=@admin", "CODEOWNERS:5=@user4 [README Owners]", "CODEOWNERS:8=@user3 [README other owners]"}},
		{"reference.md, Sections", text, "a.go", []string{"CODEOWNERS:1=@admin"}},
	})
}

// Default owners, optional sections, approvals and section names, each as
// GitLab's reference.md says and its parser does. Planted breaks: a
// later header of a name with entries not becoming the current header,
// which gave y @a; optional() true when one header is optional;
// sectionName folding case before the first header; parseHeader
// requiring the line to end after the defaults.
func TestGitLabSectionHeaders(t *testing.T) {
	defaults := "[Documentation] @docs-team\ndocs/\nREADME.md\n\n[Database] @database-team @agarcia\nmodel/db/\nmodel/db/database-setup.md @docs-team\n"
	runCases(t, "gitlab", "CODEOWNERS", []readCase{
		{"reference.md, Set default Code Owner for a section", defaults, "docs/a.md", []string{"CODEOWNERS:1=@docs-team [Documentation]"}},
		{"reference.md, Set default Code Owner for a section", defaults, "model/db/x.sql", []string{"CODEOWNERS:5=@database-team [Database]", "CODEOWNERS:5=@agarcia [Database]"}},
		{"reference.md, Set default Code Owner for a section", defaults, "model/db/database-setup.md", []string{"CODEOWNERS:7=@docs-team [Database]"}},
		{"file.rb validate_and_get_owners: a later header of the name brings its own defaults", "[D] @a\nx\n[d] @b\ny\n", "y", []string{"CODEOWNERS:3=@b [D]"}},
		{"reference.md, Section headings and names: names are case-insensitive and combined", "[Docs]\n*.md @a\n[DOCS]\ndocs/ @b\n", "docs/x.md", []string{"CODEOWNERS:4=@b [Docs]"}},
		{"section_parser.rb find_section_name: the first header is filed as written, beside the default section", "* @a\n[CODEOWNERS]\n* @b\n", "x", []string{"CODEOWNERS:1=@a", "CODEOWNERS:3=@b [CODEOWNERS]"}},
		{"section_parser.rb find_section_name: a later [codeowners] is the default section", "[S]\n* @s\n[codeowners]\n* @b\n", "x", []string{"CODEOWNERS:4=@b", "CODEOWNERS:2=@s [S]"}},
		{"reference.md: [Section name][2] @group @subgroup", "[S][2] @g @g/sub\n*.go\n", "a.go", []string{"CODEOWNERS:1=@g [S]", "CODEOWNERS:1=@g/sub [S]"}},
		{"section_parser.rb HEADER_REGEX: approvals of blanks and digits", "[S][ 3 ] @d\n*.go\n", "a.go", []string{"CODEOWNERS:1=@d [S]"}},
		{"section_parser.rb HEADER_REGEX: [x] is no approvals, and the defaults stop at its [", "[S][x] @z\n*.go\n", "a.go", []string{"no value: GitLab assigns a.go no owner in CODEOWNERS: line 2 matches it in section [S] and names no owner GitLab reads"}},
		{"section_parser.rb HEADER_REGEX: a line that starts with [ and holds a ] is a header, whatever follows", "[A]b.txt @x\n*.go\n", "a.go", []string{"CODEOWNERS:1=@x [A]"}},
		{"file.rb get_parsed_data: a line that starts with [ and holds no ] is skipped", "* @a\n[abc @b\n", "x", []string{"CODEOWNERS:1=@a"}},
		{"section_parser.rb: a section with no name is a section", "[] @e\nx\n", "x", []string{"CODEOWNERS:1=@e []"}},
		{"reference.md, Optional sections: an optional section's owners are owners", "^[Go]\n*.go @root\n", "a.go", []string{"CODEOWNERS:2=@root [Go]"}},
	})
	optional := "[Documentation]\n*.md @root\n^[Go]\n*.go @gopher\n"
	for _, c := range []struct{ text, line string }{
		{optional, "4"},
		{"^[Go]\n*.go @a\n^[go]\n*.c @b\n", "2"},
	} {
		sameCells(t, ext.Extract(t, `{"path": "a.go", "forge": "gitlab", "required": true}`, accepttest.File("CODEOWNERS", c.text)),
			"no value: GitLab assigns a.go no owner in CODEOWNERS: line "+c.line+" matches it in section [Go], which is optional")
	}
	sameCells(t, ext.Extract(t, `{"path": "a.md", "forge": "gitlab", "required": true}`, accepttest.File("CODEOWNERS", optional)), "CODEOWNERS:2=@root [Documentation]")
	// reference.md, Optional sections: "If a section is duplicated in the
	// file, and one of them is marked as optional and the other isn't, the
	// section is required."
	sameCells(t, ext.Extract(t, `{"path": "a.go", "forge": "gitlab", "required": true}`, accepttest.File("CODEOWNERS", "[Go]\n*.go @a\n^[Go]\n*.rb @b\n")), "CODEOWNERS:2=@a [Go]")
}

// Patterns as GitLab's reference.md ("Path matching") and normalize_pattern
// read them. Planted breaks: normalizePattern anchoring a pattern with a /
// inside, as gitignore does, which lost internal/README.md's deeper match;
// spaceEscapes dropping the space. A \# left escaped matches # all the
// same, as fnmatch reads the escape, so its row has no break of its own.
func TestGitLabPatterns(t *testing.T) {
	runCases(t, "gitlab", "CODEOWNERS", []readCase{
		{"reference.md, Absolute paths", "/README.md @a\n", "docs/README.md", []string{"no value: GitLab assigns docs/README.md no owner in CODEOWNERS: no entry matches it"}},
		{"reference.md, Relative paths: README.md matches in any directory", "README.md @a\n", "app/lib/README.md", []string{"CODEOWNERS:1=@a"}},
		{"reference.md, Relative paths: internal/README.md matches below any directory", "internal/README.md @a\n", "docs/api/internal/README.md", []string{"CODEOWNERS:1=@a"}},
		{"reference.md, Directory paths", "/docs/ @a\n", "docs/api/x/y.md", []string{"CODEOWNERS:1=@a"}},
		{"reference.md, Globstar paths: a trailing /** matches one level", "/docs/** @a\n", "docs/api/index.md", []string{"no value: GitLab assigns docs/api/index.md no owner in CODEOWNERS: no entry matches it"}},
		{"reference.md, Globstar paths", "/docs/**/index.md @a\n", "docs/index.md", []string{"CODEOWNERS:1=@a"}},
		{"reference.md, Wildcard paths", "/docs/*/README.md @a\n", "docs/api/README.md", []string{"CODEOWNERS:1=@a"}},
		{"file.rb normalize_pattern: a directory with no / at its end names a file alone", "/docs @a\n", "docs/a.md", []string{"no value: GitLab assigns docs/a.md no owner in CODEOWNERS: no entry matches it"}},
		{"pattern_index.rb FNM_DOTMATCH: * matches a leading .", "*.md @a\n", ".gitlab/.x.md", []string{"CODEOWNERS:1=@a"}},
		{"pattern_index.rb: no FNM_CASEFOLD", "/Docs/ @a\n", "docs/x.md", []string{"no value: GitLab assigns docs/x.md no owner in CODEOWNERS: no entry matches it"}},
		{"pattern_index.rb: no FNM_EXTGLOB, so braces are characters", "*.{md,txt} @a\n", "x.md", []string{"no value: GitLab assigns x.md no owner in CODEOWNERS: no entry matches it"}},
		{"Ruby fnmatch: a class", "/[ab]/ @a\n", "b/x", []string{"CODEOWNERS:1=@a"}},
		{"file.rb normalize_pattern: \\# is #", "\\#x @a\n", "#x", []string{"CODEOWNERS:1=@a"}},
		{"file.rb extract_entry_info and normalize_pattern: an escaped blank is a space", "a\\ b/ @a\n", "a b/x", []string{"CODEOWNERS:1=@a"}},
		{"file.rb normalize_pattern: * matches every file", "* @a\n*.md @b\n", "docs/x.go", []string{"CODEOWNERS:1=@a"}},
		{"reference.md: a later rule takes precedence", "*.md @a\ndocs/ @b\n", "docs/x.md", []string{"CODEOWNERS:2=@b"}},
		{"reference.md: a later rule takes precedence", "docs/ @b\n*.md @a\n", "docs/x.md", []string{"CODEOWNERS:2=@a"}},
	})
}

// A directory's path, with its / at its end, takes the owners
// Gitlab::CodeOwners.for_blob gives a tree: its path /dir/ matched against
// each pattern, where a directory's pattern /dir/**/* matches it, as does
// /dir/*, whose * matches nothing, and *.tf does not. Planted break:
// gitlab dropping the path's / at its end.
func TestGitLabDirectoryPaths(t *testing.T) {
	runCases(t, "gitlab", "CODEOWNERS", []readCase{
		{"code_owners.rb for_blob", "/infra/ @ops\n*.tf @tf\n", "infra/", []string{"CODEOWNERS:1=@ops"}},
		{"code_owners.rb for_blob", "/infra/* @x\n", "infra/", []string{"CODEOWNERS:1=@x"}},
		{"code_owners.rb for_blob", "/infra @x\n", "infra/", []string{"no value: GitLab assigns infra/ no owner in CODEOWNERS: no entry matches it"}},
	})
}

// Exclusions, as reference.md ("Exclusion patterns") and
// PatternIndex#entries_for_path read them: an exclusion that matches drops
// its section for the path wherever it stands in it, and only its own
// section. An entry of the same pattern later in the section replaces it,
// as parse_entry deletes and inserts by pattern. Planted breaks: match
// letting an entry after an exclusion give owners again; add keeping both
// entries of one pattern.
func TestGitLabExclusions(t *testing.T) {
	doc := "* @username\n!pom.xml\n[Ruby]\n*.rb @ruby-team\n!/config/**/*.rb\n"
	runCases(t, "gitlab", "CODEOWNERS", []readCase{
		{"reference.md, Exclusion patterns", doc, "pom.xml", []string{"no value: GitLab assigns pom.xml no owner in CODEOWNERS: an exclusion in the default section matches it"}},
		{"reference.md, Exclusion patterns", doc, "config/a/b.rb", []string{"CODEOWNERS:1=@username"}},
		{"reference.md, Exclusion patterns", doc, "app/b.rb", []string{"CODEOWNERS:1=@username", "CODEOWNERS:4=@ruby-team [Ruby]"}},
		{"reference.md: /special/*.rb @ruby-owner won't take effect as *.rb is already excluded", "* @default-owner\n!*.rb\n/special/*.rb @ruby-owner\n", "special/a.rb", []string{"no value: GitLab assigns special/a.rb no owner in CODEOWNERS: an exclusion in the default section matches it"}},
		{"reference.md: !**/generated/ excludes any file in a generated directory", "* @o\n!**/generated/\n", "a/generated/b/c.go", []string{"no value: GitLab assigns a/generated/b/c.go no owner in CODEOWNERS: an exclusion in the default section matches it"}},
		{"file.rb parse_entry: a later entry of the same pattern replaces the exclusion", "!*.rb\n*.rb @back\n", "a.rb", []string{"CODEOWNERS:2=@back"}},
		{"file.rb parse_entry: a later exclusion of the same pattern replaces the entry", "*.rb @a\n!*.rb\n", "a.rb", []string{"no value: GitLab assigns a.rb no owner in CODEOWNERS: an exclusion in the default section matches it"}},
		{"file.rb normalize_pattern: an exclusion of a bare ! is /**/**/*, every file", "* @a\n!\n", "x/y", []string{"no value: GitLab assigns x/y no owner in CODEOWNERS: an exclusion in the default section matches it"}},
	})
}

// Owners are what ReferenceExtractor finds in the rest of the line: names,
// then roles, then email addresses, each once; a word it finds none in is
// no owner, and a line whose rest holds none gives the path no owner in
// its section, defaults or not, since the rest is not empty. Planted
// breaks: scanNames taking a name after a word character; parseEntry
// taking the defaults when the rest names no owner.
func TestGitLabOwners(t *testing.T) {
	runCases(t, "gitlab", "CODEOWNERS", []readCase{
		{"reference.md: usernames, groups, emails, roles", "x @@maintainer jane@example.com @group/with-nested/subgroup @user @user\n", "x", []string{"CODEOWNERS:1=@group/with-nested/subgroup", "CODEOWNERS:1=@user", "CODEOWNERS:1=@@maintainer", "CODEOWNERS:1=jane@example.com"}},
		{"reference.md: plural roles are accepted; ROLE_REGEXP is case-insensitive", "x @@Developers @@owner, @@owner\n", "x", []string{"CODEOWNERS:1=@@Developers", "CODEOWNERS:1=@@owner"}},
		{"reference.md: owners listed in a comment are parsed", "README.md @a # @b\n", "README.md", []string{"CODEOWNERS:1=@a", "CODEOWNERS:1=@b"}},
		{"reference_extractor.rb: a word with no @ is no owner", "[S] @d\nx bob # note\n", "x", []string{"no value: GitLab assigns x no owner in CODEOWNERS: line 2 matches it in section [S] and names no owner GitLab reads"}},
		{"path_regex.rb NO_SUFFIX_REGEX: a name does not end in .git", "x @a.git\n", "x", []string{"CODEOWNERS:1=@a.gi"}},
		{"path_regex.rb NAMESPACE_FORMAT_REGEX: a name does not end in .", "x @a. @-b @_\n", "x", []string{"CODEOWNERS:1=@a", "CODEOWNERS:1=@_"}},
		{"reference_extractor.rb NAME_REGEXP and EMAIL_REGEXP: a.@b is an address and the name b", "x a.@b\n", "x", []string{"CODEOWNERS:1=@b", "CODEOWNERS:1=a.@b"}},
		{"file.rb validate_and_get_owners: no owners and no defaults", "x\n", "x", []string{"no value: GitLab assigns x no owner in CODEOWNERS: line 1 matches it in the default section and names no owner GitLab reads"}},
	})
}

// GitLab reads the first of CODEOWNERS, docs/CODEOWNERS and
// .gitlab/CODEOWNERS there is (Gitlab::CodeOwners::FILE_PATHS), and with
// none of them gives no owner. Planted break: find taking the files in
// the request's order.
func TestGitLabReadsTheFirstFileOfItsOrder(t *testing.T) {
	spec := specOf("gitlab", "a")
	files := []wire.File{accepttest.File(".gitlab/CODEOWNERS", "* @gitlab\n"), accepttest.File("docs/CODEOWNERS", "* @docs\n"), accepttest.File("CODEOWNERS", "* @root\n"), accepttest.File(".github/CODEOWNERS", "* @github\n")}
	sameCells(t, ext.Extract(t, spec, files...), "CODEOWNERS:1=@root")
	sameCells(t, ext.Extract(t, spec, files[:2]...), "docs/CODEOWNERS:1=@docs")
	sameCells(t, ext.Extract(t, spec, files[0]), ".gitlab/CODEOWNERS:1=@gitlab")
	sameCells(t, ext.Extract(t, spec, files[3]), "no value: there is no CODEOWNERS file at CODEOWNERS, docs/CODEOWNERS, .gitlab/CODEOWNERS, so GitLab assigns a no owner")
}

// A file the plugin may read otherwise than GitLab makes the rule unknown,
// naming the file and the line. Planted breaks: readFile passing a lone
// CR; sectionName comparing ß by simple folding.
func TestGitLabRefusesWhatItMayReadOtherwise(t *testing.T) {
	runCases(t, "gitlab", "CODEOWNERS", []readCase{
		{"errata counts a lone CR as a line end, GitLab does not", "* @a\rx @b\n", "x", []string{"error: CODEOWNERS:1: the line holds '\\r'..."}},
		{"GitLab takes a blob that holds a NUL for binary", "* @a\n\x00\n", "x", []string{"error: CODEOWNERS:2: the line holds '\\x00'..."}},
		{"strip and blank? differ on a blank outside ASCII", "*\u00a0@a\n", "x", []string{"error: CODEOWNERS:1: the line holds '\\u00a0'..."}},
		{"a byte order mark", "\ufeff* @a\n", "x", []string{"error: CODEOWNERS starts with a byte order mark..."}},
		{"not UTF-8", "* @a\xff\n", "x", []string{"error: CODEOWNERS is not UTF-8"}},
		{"casecmp? folds ß as ss", "[SS]\n* @a\n[ß]\n* @b\n", "x", []string{"error: CODEOWNERS:3: the sections [codeowners] and [ß] differ, and one holds a character..."}},
		{"a CRLF ends a line", "* @a\r\nx @b\r\n", "x", []string{"CODEOWNERS:2=@b"}},
	})
	big := strings.Repeat("# filler line of a comment\n", (10<<20)/27+1)
	sameCells(t, ext.Extract(t, specOf("gitlab", "x"), accepttest.File("CODEOWNERS", big)), "error: CODEOWNERS is 10485774 bytes, more than the 10485760 GitLab reads whole")
}
