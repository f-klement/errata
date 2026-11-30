package helmvalues

import (
	"fmt"
	"strings"
	"testing"

	"pgregory.net/rapid"

	"github.com/f-klement/errata/internal/extract/core"
	"github.com/f-klement/errata/internal/extract/extracttest"
)

// Any values file reads without a crash, into images each at a line of the
// file with a path as its origin, or is refused.
func FuzzHelmValues(f *testing.F) {
	f.Add("image:\n  registry: r\n  repository: a\n  tag: \"1\"\n")
	f.Add("x: &a {repository: a, digest: d}\ny: {image: *a, sideImage: b}\nl: [{image: c}]\n")
	f.Add("image: {repository: \"{{ .x }}\", tag: 1.10}\n---\n\"a.b\": {image: z}\n")
	f.Fuzz(func(t *testing.T, body string) {
		x, err := Images("values.yaml", 1<<16, parsers)
		if err != nil {
			t.Fatal(err)
		}
		if len(body) > 1<<16 {
			return
		}
		got, err := x.(core.FileReader).FromShared([]byte(body), &core.Spent{})
		if err != nil {
			return
		}
		lines := core.LastLine([]byte(body))
		for _, v := range got {
			if v.At.File != "values.yaml" || v.At.Line < 1 || v.At.Line > lines || v.Origin == "" || v.Text == "" {
				t.Fatalf("%q at %s:%d of %d lines, from %q", v.Text, v.At.File, v.At.Line, lines, v.Origin)
			}
		}
	})
}

// A generated values file of nested sections, each with an image written
// as a string, as a repository with a tag, or with a registry and a digest
// too, among keys that name no image: every image comes back once, joined
// as the chart's template writes it, in file order, inside the file at the
// line of its string or its repository.
func TestPropertyImagesSitAtTheirLine(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		w := extracttest.LineWriter{End: func() string { return "\n" }}
		var want []string
		word := rapid.StringMatching(`[a-z][a-z0-9]{0,5}`)
		for s := range rapid.IntRange(1, 5).Draw(t, "sections") {
			w.Add("s%d:", s)
			w.Add("  replicas: %d", s)
			switch rapid.IntRange(0, 3).Draw(t, "shape") {
			case 0:
				ref := word.Draw(t, "repository") + ":" + word.Draw(t, "tag")
				line := w.Add("  image: %q", ref)
				want = append(want, fmt.Sprintf("%s@%d [s%d.image]", ref, line, s))
			case 1:
				w.Add("  image:")
				repo := word.Draw(t, "repository")
				line := w.Add("    repository: %s", repo)
				tag := word.Draw(t, "tag")
				w.Add("    tag: %q", tag)
				want = append(want, fmt.Sprintf("%s:%s@%d [s%d.image]", repo, tag, line, s))
			case 2:
				w.Add("  workerImage:")
				reg := word.Draw(t, "registry") + ".io"
				w.Add("    registry: %s", reg)
				w.Add("    pullPolicy: Always")
				repo := word.Draw(t, "repository")
				line := w.Add("    repository: org/%s", repo)
				digest := word.Draw(t, "digest")
				w.Add("    digest: sha256:%s", digest)
				want = append(want, fmt.Sprintf("%s/org/%s@sha256:%s@%d [s%d.workerImage]", reg, repo, digest, line, s))
			default:
				w.Add("  imagePullPolicy: Always")
			}
		}
		data := w.Text.String()
		x, err := Images("values.yaml", 0, parsers)
		if err != nil {
			t.Fatal(err)
		}
		got, _ := x.(core.FileReader).FromShared([]byte(data), &core.Spent{})
		fileLines := strings.Split(data, "\n")
		var texts []string
		for _, v := range got {
			extracttest.CheckLine(t, v, fileLines, []byte(data))
			texts = append(texts, fmt.Sprintf("%s@%d [%s]", v.Text, v.At.Line, v.Origin))
		}
		if g, w := strings.Join(texts, " "), strings.Join(want, " "); g != w {
			t.Fatalf("got  %s\nwant %s\n%s", g, w, data)
		}
	})
}
