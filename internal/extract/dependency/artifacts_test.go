package dependency

import (
	"os"
	"strings"
	"testing"
)

// The grouping of declarations by artifact gives the cases of
// internal/ext/maven/testdata/artifacts.txt. The maven plugin holds the
// same code, since no reader imports a plugin, and its test reads the same
// table, so a change to one copy fails until the other agrees. The planted
// break: shared's count of the keys known less deep needing two.
func TestArtifactsShared(t *testing.T) {
	sharedCases(t, "../../ext/maven/testdata/artifacts.txt", func(xs [][4]string) []bool {
		c := newArtifacts()
		arts := make([]artifact, len(xs))
		for i, f := range xs {
			arts[i] = newArtifact(f[0], f[1], f[2], f[0] != "?", f[1] != "?", f[2] != "?")
			c.add(arts[i])
		}
		got := make([]bool, len(xs))
		for i, x := range arts {
			got[i] = c.shared(x)
		}
		return got
	})
}

// sharedCases runs group on each case of the table at file, a block of
// lines of three keys and a verdict, and fails t where the verdicts it
// gives are not the table's.
func sharedCases(t *testing.T, file string, group func([][4]string) []bool) {
	t.Helper()
	data, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	cases := 0
	for _, block := range strings.Split(string(data), "\n\n") {
		name, rows := "", [][4]string{}
		for _, line := range strings.Split(block, "\n") {
			f := strings.Fields(line)
			switch {
			case len(f) > 0 && f[0] == "#":
				name = strings.TrimPrefix(line, "# ")
			case len(f) == 4:
				rows = append(rows, [4]string{f[0], f[1], f[2], f[3]})
			case len(f) != 0:
				t.Fatalf("%s: a line of %d fields: %q", file, len(f), line)
			}
		}
		if len(rows) == 0 {
			continue
		}
		cases++
		for i, got := range group(rows) {
			if want := rows[i][3] == "shared"; got != want {
				t.Errorf("%s: %s: line %d of the case: shared %v, want %v", file, name, i+1, got, want)
			}
		}
	}
	if cases < 10 {
		t.Errorf("%s holds %d cases, fewer than the 10 it was written with", file, cases)
	}
}
