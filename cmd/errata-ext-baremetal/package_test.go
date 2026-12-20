package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/cli"
	"github.com/f-klement/errata/internal/plugin/plugintest"
)

// packageConfig holds the rules the package acceptance names: the
// version of nginx installed on the host, dpkg's whole version, agrees
// under syntax: deb with the version the Dockerfile pins, and satisfies
// the security floor debian/control states; and telnetd, which dpkg does
// not know, stays off the host. allow_empty is set on the host's version
// in the first rule only so the test can show that a package not
// installed still makes the rule unknown under it; the reference tells
// authors to leave it off.
const packageConfig = `checks:
  - id: nginx-matches-image
    reason: the NAS runs the nginx release the image pins
    scope: live
    provider: baremetal
    extract:
      host:  {live: {provider: baremetal, object: {host: admin@nas1, package: nginx}, read: {regex: {pattern: '^(.+)$'}}}}
      image: {regex: {file: Dockerfile, pattern: 'nginx=(\S+)'}}
    allow_empty: [host]
    agree: [host, image]
    compare: semver
    syntax: deb
  - id: nginx-has-the-security-fix
    reason: the NAS runs an nginx at or above the security release the package depends on
    scope: live
    provider: baremetal
    extract:
      host:  {live: {provider: baremetal, object: {host: admin@nas1, package: nginx}, read: {regex: {pattern: '^(.+)$'}}}}
      floor: {regex: {file: debian/control, pattern: 'nginx \(([^)]+)\)'}}
    agree: [host, floor]
    compare: semver
    syntax: deb
  - id: no-telnetd
    reason: nothing on the NAS listens for telnet
    scope: live
    provider: baremetal
    extract:
      telnetd: {live: {provider: baremetal, object: {host: admin@nas1, package: telnetd}, read: {exists: {}}}}
    assert: telnetd == ['false']
`

// packageRepo is repo with packageConfig in place of config, a
// Dockerfile that pins Debian's nginx 1.22.1-9+deb12u2, and a
// debian/control whose package depends on that release or a later one.
func packageRepo(t *testing.T) string {
	t.Helper()
	root := plug.Repo(t, nil)
	plugintest.Write(t, filepath.Join(root, "errata.yaml"), packageConfig, 0o644)
	plugintest.Write(t, filepath.Join(root, "Dockerfile"), "FROM debian:12\nRUN apt-get install -y nginx=1.22.1-9+deb12u2\n", 0o644)
	if err := os.MkdirAll(filepath.Join(root, "debian"), 0o755); err != nil {
		t.Fatal(err)
	}
	plugintest.Write(t, filepath.Join(root, "debian", "control"), "Package: nas-web\nDepends: nginx (>= 1.22.1-9+deb12u2)\n", 0o644)
	git := exec.CommandContext(t.Context(), "git", "add", "-A")
	git.Dir = root
	if out, err := git.CombinedOutput(); err != nil {
		t.Fatalf("git add: %v\n%s", err, out)
	}
	return root
}

// The package acceptance's check: errata reads the version of nginx that
// dpkg says is installed through the plugin over ssh, and reads it, the
// Dockerfile's pin and debian/control's floor as dpkg orders versions.
// The host agrees with the pin when it runs that version, with or
// without an epoch of 0, and not when it runs another epoch, another
// security revision, another release or a release candidate. It meets
// the floor at the floor's revision and above, where deb12u10 is above
// deb12u2 as numbers, and an epoch of 1 above any version without one;
// it misses the floor below it, a release candidate among them. A value
// that starts with no digit is no dpkg version, so both rules are
// unknown with the version's reason, allow_empty or not. A package dpkg
// does not know is false for exists, and the rule that it stays off
// holds. A package removed with its configuration kept is not installed,
// and the version rules are unknown, allow_empty or not. No core change
// was needed: the regex reader reads the reply, and compare: semver with
// syntax: deb the versions. Planted breaks: config-files read as
// installed; the not installed answer replied as an empty version.
func TestTheInstalledVersionAgreesWithThePinAsDpkgOrdersIt(t *testing.T) {
	root := packageRepo(t)
	const pinFalse, floorFalse = "FALSE nginx-matches-image", "FALSE nginx-has-the-security-fix"
	host(t, "", true)
	for _, c := range []struct {
		version    string
		pin, floor bool
	}{
		{"1.22.1-9+deb12u2", true, true},
		{"0:1.22.1-9+deb12u2", true, true},
		{"1.22.1-9+deb12u10", false, true},
		{"1:1.22.1-9+deb12u2", false, true},
		{"1.24.0-1", false, true},
		{"1.22.1-9+deb12u1", false, false},
		{"1.22.1-9", false, false},
		{"1.22.1~rc1-1", false, false},
	} {
		plugintest.Write(t, filepath.Join(fakeDir, "package"), "install ok installed "+c.version+"\n", 0o644)
		code, out := plug.Check(t, root)
		wantCode := cli.ExitOK
		if !c.pin || !c.floor {
			wantCode = cli.ExitErrata
		}
		if code != wantCode || strings.Contains(out, pinFalse) == c.pin || strings.Contains(out, floorFalse) == c.floor || strings.Contains(out, "UNKNOWN") || strings.Contains(out, "no-telnetd") || !strings.Contains(out, "ran 3, skipped 0") {
			t.Errorf("installed %s: exit %d, want %d with the pin holding %v and the floor %v:\n%s", c.version, code, wantCode, c.pin, c.floor, out)
		}
	}
	plugintest.Write(t, filepath.Join(fakeDir, "package"), "install ok installed git20230101-1\n", 0o644)
	if code, out := plug.Check(t, root); code != cli.ExitErrata || !strings.Contains(out, "UNKNOWN nginx-matches-image") || !strings.Contains(out, "UNKNOWN nginx-has-the-security-fix") ||
		!strings.Contains(out, "compare semver reads every value as a version or a range") || !strings.Contains(out, "where a digit starts one") || strings.Contains(out, "FALSE") {
		t.Errorf("installed git20230101-1: exit %d, want 1 with both version rules unknown for the version's first character:\n%s", code, out)
	}
	plugintest.Write(t, filepath.Join(fakeDir, "package"), "deinstall ok config-files 1.22.1-9\n", 0o644)
	if code, out := plug.Check(t, root); code != cli.ExitErrata || !strings.Contains(out, "UNKNOWN nginx-matches-image") || !strings.Contains(out, "UNKNOWN nginx-has-the-security-fix") || !strings.Contains(out, "replied with no file") {
		t.Errorf("removed with its configuration kept: exit %d, want 1 with the version rules unknown:\n%s", code, out)
	}
}
