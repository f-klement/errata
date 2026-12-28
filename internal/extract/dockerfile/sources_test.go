package dockerfile

import (
	"fmt"
	"strings"
	"testing"
)

// Sources is each word a COPY or an ADD reads from the context, expanded
// against its stage's ARG and ENV as BuildKit expands it, at its own line,
// with the destination, --from, a heredoc and an http fetch left out, and
// an ADD that may name a Git repository and a word only the build knows
// not literal. Planted breaks: copied keeping the last word, which gave
// the destination; hasFrom matching --from only as a whole flag, which
// read --from=build.
func TestSourcesAreWhatACopyReads(t *testing.T) {
	data := "FROM a AS build\nARG D=src\nENV E=etc\nCOPY --chown=1 go.mod \\\n  ${D}/main.go ./\nCOPY --from=build /out /out\nCOPY <<EOF /x\nhi\nEOF\nADD https://x.example/a.tgz git@host:r.git ${E} /y\nCOPY [\"${NOPE}\", \"/z\"]\n"
	got, err := Sources([]byte(data), 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	var shown []string
	for _, s := range got {
		shown = append(shown, fmt.Sprintf("%s %d %s %v", s.Instruction, s.Line, s.Path, s.Literal))
	}
	want := []string{"COPY 4 go.mod true", "COPY 5 src/main.go true", "ADD 10 git@host:r.git false", "ADD 10 etc true", "COPY 11 ${NOPE} false"}
	if strings.Join(shown, "\n") != strings.Join(want, "\n") {
		t.Fatalf("got\n  %s\nwant\n  %s", strings.Join(shown, "\n  "), strings.Join(want, "\n  "))
	}
}

// A COPY of one word is refused at its line, as docker build refuses it,
// and so is a file that does not parse. Planted break: copied taking one
// word as a source with no destination.
func TestSourcesRefuseWhatDockerBuildRefuses(t *testing.T) {
	for data, want := range map[string]string{
		"FROM a\nCOPY x\n":   "line 2: COPY takes one source or more and a destination",
		"COPY a b\nFROM a\n": "line 1: COPY comes before the first FROM",
	} {
		_, err := Sources([]byte(data), 1<<20)
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: got %v, want %q", data, err, want)
		}
	}
}

// A word BuildKit reads as a heredoc is no source in the JSON form too,
// which has no heredocs; a word that only starts with << but is no
// heredoc's is one. Planted break: source skipping a heredoc's word only
// in an instruction with heredocs, which read <<x.
func TestAHeredocWordIsNoSource(t *testing.T) {
	got, err := Sources([]byte("FROM a\nCOPY [\"<<x\", \"<<-y\", \"<<\", \"/z\"]\n"), 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].Path != "<<" {
		t.Fatalf("got %+v, want the one source <<", got)
	}
}

// A Dockerfile over max_bytes divided by parseShare is refused, as an
// entry of the dockerfile kind refuses it, and one at it reads. Planted
// break: the limit taken as max_bytes times parseShare.
func TestSourcesRefuseAFileOverTheParseLimit(t *testing.T) {
	const maxBytes = parseShare * 64
	at := "FROM a\nCOPY " + strings.Repeat("x", 64-len("FROM a\nCOPY  /\n")) + " /\n"
	if got, err := Sources([]byte(at), maxBytes); err != nil || len(got) != 1 {
		t.Fatalf("a file at the limit: %d sources, %v", len(got), err)
	}
	_, err := Sources([]byte(at+"\n"), maxBytes)
	if err == nil || !strings.Contains(err.Error(), "the file is 65 bytes, over the limit of 64 that BuildKit's parser is given") {
		t.Fatalf("got %v, want the refusal of a file over the limit", err)
	}
}
