package extracttest

import (
	"slices"
	"strings"
	"testing"
)

// An oracle runs as the neutral user in the neutral home, whoever writes the
// corpus, for WriteCorpus and WriteCorpusEach alike: a value of ${HOME} or ~
// goes into the corpus as /home/user, and the corpus is published. The
// planted break: runOracle with this process's environment, whose HOME and
// USER the test sets to another user's.
func TestOracleRunsInTheNeutralHome(t *testing.T) {
	t.Setenv("HOME", "/home/someone")
	t.Setenv("USER", "someone")
	t.Setenv("LOGNAME", "someone")
	got := runOracle(t, []string{"sh", "-c", `printf '%s|%s|%s|%s\n' "$HOME" "$USER" "$LOGNAME" ~/a`})
	want := NeutralHome + "|" + NeutralUser + "|" + NeutralUser + "|" + NeutralHome + "/a\n"
	if got != want {
		t.Errorf("the oracle saw %q, want %q", got, want)
	}
	if env := strings.Join(OracleEnv(), "\n"); strings.Contains(env, "someone") {
		t.Errorf("the oracle's environment keeps the caller's user:\n%s", env)
	}
}

// An oracle sees no variable of the caller's but PATH, and the locale is
// C.UTF-8 whatever the caller's, so a reference an input makes, such as a
// dotenv file's $A, reads unset in every corpus, whatever the shell that
// wrote it had set. The planted breaks: OracleEnv built from os.Environ()
// again, with the three names replaced; one more variable passed; the
// locale left out.
func TestOracleSeesNoVariableOfTheCaller(t *testing.T) {
	t.Setenv("A", "callers")
	t.Setenv("LANG", "de_DE.UTF-8")
	got := runOracle(t, []string{"sh", "-c", `printf '%s|%s|%s\n' "${A-unset}" "${LANG-unset}" "$LC_ALL"`})
	if want := "unset|unset|C.UTF-8\n"; got != want {
		t.Errorf("the oracle saw %q, want %q", got, want)
	}
	var names []string
	for _, kv := range OracleEnv() {
		name, _, _ := strings.Cut(kv, "=")
		names = append(names, name)
	}
	slices.Sort(names)
	if want := []string{"HOME", "LC_ALL", "LOGNAME", "PATH", "USER"}; !slices.Equal(names, want) {
		t.Errorf("the oracle's environment names %v, want %v", names, want)
	}
}
