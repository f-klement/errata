package check

import (
	"strings"
	"testing"
)

// A host's directory in a fixture is the host with each byte but a
// letter, a digit, '-', '_', '.' and '@' written as %XX, so no separator,
// glob character, drive colon or control character is left in it and two
// hosts never share one; a host that would name its entry's or its
// provider's directory, end on a dot Windows drops, take another host's
// .none, or pass a directory name's length is refused. The planted
// breaks: each byte kept; the . and .. refusal removed; the trailing
// dot's refusal removed; the .none refusal removed; the .none refusal
// made to tell case, which let web1.NONE's directory be web1's .none on
// macOS and Windows; the length bound removed.
func TestHostDir(t *testing.T) {
	for host, want := range map[string]string{
		"nas1":                  "nas1",
		"web-1.lan":             "web-1.lan",
		"admin@10.0.0.7":        "admin@10.0.0.7",
		"ssh://admin@nas1:2222": "ssh%3A%2F%2Fadmin@nas1%3A2222",
		"*":                     "%2A",
		"web?[1]":               "web%3F%5B1%5D",
		`a\b`:                   "a%5Cb",
		"a b":                   "a%20b",
		"50%":                   "50%25",
		"a\nb":                  "a%0Ab",
		"né":                    "n%C3%A9",
		"../web1":               "..%2Fweb1",
		"C:":                    "C%3A",
		".hidden":               ".hidden",
		"...x":                  "...x",
	} {
		got, err := HostDir(host)
		if err != nil || got != want {
			t.Errorf("HostDir(%q) = %q, %v; want %q", host, got, err, want)
		}
	}
	for host, want := range map[string]string{
		"":                       "the host is empty",
		".":                      `the host "." would name its entry's own directory or its provider's`,
		"..":                     `the host ".." would name its entry's own directory`,
		"nas1.":                  `the host "nas1." ends with a dot, which Windows drops`,
		"web1.none":              `the host "web1.none" ends with .none`,
		"web1.NONE":              `the host "web1.NONE" ends with .none in some case`,
		"web1.NoNe":              `the host "web1.NoNe" ends with .none in some case`,
		strings.Repeat("a", 256): "is 256 bytes as a directory name, over the limit of 255",
		strings.Repeat("/", 86):  "is 258 bytes as a directory name",
	} {
		if got, err := HostDir(host); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("HostDir(%q) = %q, %v; want %q", host, got, err, want)
		}
	}
	if got, err := HostDir(strings.Repeat("a", 255)); err != nil || len(got) != 255 {
		t.Errorf("a host of 255 bytes: %d bytes, %v; want it kept", len(got), err)
	}
}

// The hosts of one entry each have a directory of their own: two that
// differ in case alone, which macOS and Windows open as one, are refused,
// and so is any host HostDir refuses. The planted break: the case compare
// removed.
func TestHostDirs(t *testing.T) {
	got, err := HostDirs([]string{"nas1", "nas2", "a/b"})
	if err != nil || strings.Join(got, " ") != "nas1 nas2 a%2Fb" {
		t.Fatalf("HostDirs = %q, %v", got, err)
	}
	for _, hosts := range [][]string{{"nas1", "NAS1"}, {"a/b", "A/B"}} {
		if _, err := HostDirs(hosts); err == nil || !strings.Contains(err.Error(), "differ in case alone") {
			t.Errorf("HostDirs(%q): %v, want the two refused", hosts, err)
		}
	}
	if _, err := HostDirs([]string{"nas1", ".."}); err == nil || !strings.Contains(err.Error(), `the host ".." would name`) {
		t.Errorf("HostDirs with ..: %v, want it refused", err)
	}
}

// A recorded reply's directory is its entry's, and for an entry with hosts
// the host's below it; a host with no directory of its own is refused. The
// planted break: OnHost ignored.
func TestRecordedDir(t *testing.T) {
	for _, tc := range []struct {
		r    Recorded
		want string
	}{
		{Recorded{Provider: "baremetal", Entry: "running"}, "_live/baremetal/running"},
		{Recorded{Provider: "baremetal", Entry: "running", Host: "a/b", OnHost: true}, "_live/baremetal/running/a%2Fb"},
	} {
		if got, err := tc.r.Dir(); err != nil || got != tc.want {
			t.Errorf("%+v: %q, %v; want %q", tc.r, got, err, tc.want)
		}
	}
	if _, err := (Recorded{Provider: "baremetal", Entry: "running", OnHost: true}).Dir(); err == nil || !strings.Contains(err.Error(), "the host is empty") {
		t.Errorf("an empty host: %v, want it refused", err)
	}
}
