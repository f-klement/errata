package dockerbuild

import (
	"strconv"
	"strings"
	"testing"
)

// Each directive is read as BuildKit reads it, in any case of its name,
// past a byte order mark, at its line as errata counts lines: a lone \r
// is no line end to BuildKit, so it stays in the value, and errata counts
// the line after it. syntax and check are read past a #! line, which ends
// escape's, as Parse reads it. A Containerfile reads as a Dockerfile. Planted breaks:
// escapeOf skipping a #! line, as DetectSyntax does, which read the
// escape past it; the line of BuildKit's count kept, which named line 2
// for 3.
func TestDirectivesAreReadAsBuildKitReadsThem(t *testing.T) {
	f := file("Containerfile", "\uFEFF# SYNTAX = docker/dockerfile:1.7 x\r\n# escape=`\n# check=skip=all\nFROM a\n")
	same(t, ext.Extract(t, `{"directive": "*"}`, f),
		"Containerfile:1=docker/dockerfile:1.7 key syntax when directive.syntax",
		"Containerfile:2=` key escape when directive.escape",
		"Containerfile:3=skip=all key check when directive.check")
	cr := file("Dockerfile", "# syntax=a\r# not=one\n# check=skip=all\nFROM a\n")
	same(t, ext.Extract(t, `{"directive": "check"}`, cr), "Dockerfile:3=skip=all key check")
	bang := file("Dockerfile", "#!/usr/bin/env buildctl\n# syntax=docker/dockerfile:1\n# escape=`\n# check=error=true\nFROM a\n")
	same(t, ext.Extract(t, `{"directive": "*"}`, bang),
		"Dockerfile:2=docker/dockerfile:1 key syntax when directive.syntax",
		"Dockerfile:4=error=true key check when directive.check")
	same(t, ext.Extract(t, `{"directive": "Syntax"}`, bang), "Dockerfile:2=docker/dockerfile:1 key syntax")
	same(t, ext.Extract(t, `{"directive": "escape"}`, bang), `no value: Dockerfile sets no parser directive, "escape"`)
	same(t, ext.Extract(t, `{"directive": "escape"}`, file("Dockerfile", "  # escape=`\nFROM a\n")), "Dockerfile:1=` key escape")
}

// check is read as the dockerfile frontend reads it: its first word,
// which the linter must take. An option after a space is dropped, and a ;
// with a space after it leaves an empty option, which the linter refuses,
// so the build fails; that refusal leaves the other directives as they
// are. Planted breaks: the whole value taken, which gave
// "skip=all error=true"; checkOf not asking the linter, which read the
// refused value.
func TestCheckIsItsFirstWord(t *testing.T) {
	same(t, ext.Extract(t, `{"directive": "check"}`, file("Dockerfile", "# check=skip=all error=true\nFROM a\n")), "Dockerfile:1=skip=all key check")
	refused := file("Dockerfile", "# syntax=a\n# check=skip=JSONArgsRecommended; error=true\nFROM a\n")
	failsWith(t, ext.Extract(t, `{"directive": "check"}`, refused), `Dockerfile:2: BuildKit refuses the check directive "skip=JSONArgsRecommended;": invalid check option ""`)
	failsWith(t, ext.Extract(t, `{"directive": "*"}`, refused), "Dockerfile:2: BuildKit refuses the check directive")
	same(t, ext.Extract(t, `{"directive": "syntax"}`, refused), "Dockerfile:1=a key syntax")
}

// syntax is read as the dockerfile builder reads it: its first word, the
// image it runs as the frontend, in a # comment, a // comment and past a
// #! line. The whole value is that image's command line, which no rule
// reads. Planted break: DetectSyntax's second result taken, which gave
// "docker/dockerfile:1.7 --foo".
func TestSyntaxIsItsFirstWord(t *testing.T) {
	for df, want := range map[string]string{
		"# syntax=docker/dockerfile:1.7 --foo\nFROM a\n": "Dockerfile:1=docker/dockerfile:1.7 key syntax",
		"//syntax=img:1 extra\nFROM a\n":                 "Dockerfile:1=img:1 key syntax",
		"#!/bin/sh\n# syntax = a/b:c  d  \nFROM a\n":     "Dockerfile:2=a/b:c key syntax",
	} {
		same(t, ext.Extract(t, `{"directive": "syntax"}`, file("Dockerfile", df)), want)
	}
}

// A syntax directive whose image distribution/reference's
// ParseNormalizedNamed refuses makes the rule unknown, since the builder
// parses the image with it and the build fails (verify 2 of #96, against
// BuildKit v0.35.1 and distribution/reference v0.6.0 in a pod), and every
// image it takes is read. A value after a lone carriage return runs on,
// so a\r# is the image. Planted break: syntaxOf not parsing the image.
func TestASyntaxBuildKitRefusesIsAnError(t *testing.T) {
	for df, value := range map[string]string{
		"# syntax=UPPER\nFROM a\n":                          "UPPER",
		"# syntax=df:\nFROM a\n":                            "df:",
		"# syntax=:1\nFROM a\n":                             ":1",
		"# syntax=img:-bad\nFROM a\n":                       "img:-bad",
		"# syntax=a//b\nFROM a\n":                           "a//b",
		"# syntax=docker/dockerfile:1@sha256:abc\nFROM a\n": "docker/dockerfile:1@sha256:abc",
		"# syntax=a\tb c\nFROM a\n":                         "a\tb",
		"# syntax=a\r# not=one\n# check=skip=all\nFROM a\n": "a\r#",
		`{"syntax": ""}`:                                    "",
		`{"syntax": "a b"}`:                                 "a b",
		`{"syntax": " docker/dockerfile:1"}`:                " docker/dockerfile:1",
	} {
		for _, spec := range []string{`{"directive": "syntax"}`, `{"directive": "*"}`} {
			failsWith(t, ext.Extract(t, spec, file("Dockerfile", df)), "BuildKit refuses the syntax directive "+strconv.Quote(value)+": ")
		}
	}
	digest := "docker/dockerfile@sha256:" + strings.Repeat("a", 64)
	for df, want := range map[string]string{
		"# syntax=Docker/dockerfile:1\nFROM a\n": "Dockerfile:1=Docker/dockerfile:1 key syntax",
		"# syntax=localhost:5000/df:1\nFROM a\n": "Dockerfile:1=localhost:5000/df:1 key syntax",
		"# syntax=" + digest + "\nFROM a\n":      "Dockerfile:1=" + digest + " key syntax",
	} {
		same(t, ext.Extract(t, `{"directive": "syntax"}`, file("Dockerfile", df)), want)
	}
}

// A directive Parse refuses makes the rule unknown at its line: one
// written twice and an escape other than \ and `. Planted break: escapeOf
// dropping the parser's error.
func TestADirectiveParseRefusesIsAnError(t *testing.T) {
	failsWith(t, ext.Extract(t, `{"directive": "syntax"}`, file("Dockerfile", "# syntax=a\n# syntax=b\nFROM a\n")), "Dockerfile:2: only one syntax parser directive can be used")
	failsWith(t, ext.Extract(t, `{"directive": "*"}`, file("Dockerfile", "# escape=x\nFROM a\n")), "Dockerfile:1: invalid escape token 'x'")
}

// A .dockerignore's patterns are what BuildKit's client reads: a comment
// only at the line's start, each pattern trimmed and cleaned, a leading /
// dropped and ! kept, each at its line. Planted break: TrimSpace before
// the comment test, which skipped " #x".
func TestPatternsAreReadAsBuildKitReadsThem(t *testing.T) {
	f := file(".dockerignore", "\uFEFF# comment\n  /node_modules/ \r\n #x\n!./src//keep\n\n**/*.log\n")
	same(t, ext.Extract(t, `{"ignored": "patterns"}`, f),
		".dockerignore:2=node_modules",
		".dockerignore:3=#x",
		".dockerignore:4=!src/keep",
		".dockerignore:6=**/*.log")
}

// copies gives each path a Dockerfile copies that its ignore file
// excludes, at its line, with the ignore file as its condition: excluded
// wholly, by a plain pattern or one with a wildcard, literal; excluded where a pattern with ! may bring a file below
// back, or through a wildcard a pattern may match, or a variable only the
// build knows, not literal. A path kept, one copied --from a stage and a
// heredoc give none. A pattern with ! that only starts with the same
// letters brings nothing back below. Planted breaks: skipped ignoring the
// patterns with !, which made docs literal; skipped matching a prefix
// without its /, which made cmd not literal beside !cmdline.
func TestCopiesExcludedAreGiven(t *testing.T) {
	df := file("Dockerfile", `FROM golang AS build
ARG SRC=cmd
COPY go.mod go.sum ./
COPY ${SRC} ./cmd
COPY dist/app.js docs README.md *.go /app/
COPY ${UNKNOWN} /x
COPY --from=build /out /out
COPY <<EOF /etc/x
hello
EOF
ADD https://example.com/a.tgz /a
`)
	ig := file(".dockerignore", "cmd\ndist\ndocs\n!docs/keep.md\n")
	same(t, ext.Extract(t, `{"ignored": "copies"}`, df, ig),
		"Dockerfile:4=cmd key COPY when .dockerignore",
		"Dockerfile:5=dist/app.js key COPY when .dockerignore",
		"Dockerfile:5=docs (not literal) key COPY when .dockerignore",
		"Dockerfile:6=${UNKNOWN} (not literal) key COPY when .dockerignore")
	prefix := file(".dockerignore", "cmd\n!cmdline\n")
	same(t, ext.Extract(t, `{"ignored": "copies"}`, df, prefix),
		"Dockerfile:4=cmd key COPY when .dockerignore",
		"Dockerfile:6=${UNKNOWN} (not literal) key COPY when .dockerignore")
	wild := file(".dockerignore", "node_modules\n")
	same(t, ext.Extract(t, `{"ignored": "copies"}`, df, wild), "Dockerfile:6=${UNKNOWN} (not literal) key COPY when .dockerignore")
	globbed := file(".dockerignore", "*.md\n")
	same(t, ext.Extract(t, `{"ignored": "copies"}`, df, globbed),
		"Dockerfile:5=README.md key COPY when .dockerignore",
		"Dockerfile:5=*.go (not literal) key COPY when .dockerignore",
		"Dockerfile:6=${UNKNOWN} (not literal) key COPY when .dockerignore")
}

// The ignore file is the one BuildKit reads: <Dockerfile>.dockerignore
// beside the Dockerfile first, then the context's, the Dockerfile's
// directory unless context names another; none excludes nothing. An empty
// <Dockerfile>.dockerignore excludes nothing in BuildKit's own dockerfile
// frontend, and a frontend image reads the context's in its place
// (dockerui's dockerIgnorePatterns, the reviewer's i02), so what the
// context's excludes comes not literal, saying so. A name that differs in
// case alone is refused. Planted breaks: ignoreFor taking the context's
// first; ignoreFor taking an empty one as any other, which gave no value
// for i02.
func TestTheIgnoreFileIsTheOneBuildKitReads(t *testing.T) {
	df := file("app/Dockerfile", "FROM a\nCOPY secret.txt /\n")
	own := file("app/Dockerfile.dockerignore", "# nothing\n")
	empty := file("app/Dockerfile.dockerignore", "")
	ctx := file("app/.dockerignore", "secret.txt\n")
	same(t, ext.Extract(t, `{"ignored": "copies"}`, df, ctx), "app/Dockerfile:2=secret.txt key COPY when app/.dockerignore")
	same(t, ext.Extract(t, `{"ignored": "copies"}`, df, own, ctx), "no value: the ignore file of the build excludes nothing that app/Dockerfile copies from its build context")
	same(t, ext.Extract(t, `{"ignored": "copies"}`, df, empty, ctx), "app/Dockerfile:2=secret.txt (not literal) key COPY when app/.dockerignore, if the build runs a frontend image, which reads it in place of the empty app/Dockerfile.dockerignore")
	same(t, ext.Extract(t, `{"ignored": "copies"}`, df, empty), "no value: the ignore file of the build excludes nothing that app/Dockerfile copies from its build context")
	top := file(".dockerignore", "secret.txt\n")
	same(t, ext.Extract(t, `{"ignored": "copies", "context": "."}`, df, top), "app/Dockerfile:2=secret.txt key COPY when .dockerignore")
	same(t, ext.Extract(t, `{"ignored": "copies"}`, df), "no value: the ignore file of the build excludes nothing that app/Dockerfile copies from its build context")
	failsWith(t, ext.Extract(t, `{"ignored": "copies"}`, df, file("app/.DockerIgnore", "x\n")), "app/.DockerIgnore: where the file system ignores case, as macOS's does, docker build may open it as app/.dockerignore")
}
