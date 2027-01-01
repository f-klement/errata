package gradle

import (
	"io/fs"
	"os"
	"path"
	"strings"
	"testing"
)

// buildFiles is the files of the build in testdata/realworld/dir, the
// script first, as a request carries them.
func buildFiles(t *testing.T, dir, script string) []string {
	t.Helper()
	root := path.Join("testdata/realworld", dir)
	out := []string{script, ""}
	err := fs.WalkDir(os.DirFS(root), ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, err := os.ReadFile(path.Join(root, p))
		if p == script {
			out[1] = string(b)
		} else {
			out = append(out, p, string(b))
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// Builds of the real world under the allowlist, each evaluated by Gradle
// 9.9.4 in a pod (#402, fix 6), with what it printed in gradle. P1 and
// P2 are plain builds of core plugins, which keep their literals; BS2's
// buildSrc is its own build and keeps its own. The builds gradle init
// and Spring Initializr generate lose every literal: a settings plugin
// outside the core set (init), a portal plugin (Spring), and in both
// java { toolchain { } } and a call on tasks. Android Studio's template
// applies the Android plugin by a catalog alias, which is off the list
// too; it was not run, since the Android plugin needs an SDK. The
// planted breaks: those of the allowlist.
func TestRealWorldBuilds(t *testing.T) {
	for _, c := range []struct{ dir, script, path, gradle, want string }{
		{"P1", "app/build.gradle", "version", "1.2.0", "gradle.properties:1=1.2.0"},
		{"P1", "app/build.gradle", "group", "org.example", "app/build.gradle:6=org.example"},
		{"P1", "app/build.gradle", "description", "Library 1.2.0", "app/build.gradle:8=Library 1.2.0"},
		{"P1", "app/build.gradle", "java.sourceCompatibility", "17", "app/build.gradle:20=17"},
		{"P2", "app/build.gradle.kts", "version", "1.2.0", "gradle.properties:1=1.2.0"},
		{"P2", "app/build.gradle.kts", "group", "org.example", "app/build.gradle.kts:7=org.example"},
		{"BS2", "buildSrc/build.gradle", "version", "2", "buildSrc/gradle.properties:1=2"},
		{"BS2", "app/build.gradle", "version", "1", "app/build.gradle:1=x (not literal)"},
		{"INIT-G", "app/build.gradle", "application.mainClass", "demo.App", "app/build.gradle:37=demo.App (not literal)"},
		{"INIT-K", "app/build.gradle.kts", "application.mainClass", "demo.App", "app/build.gradle.kts:37=demo.App (not literal)"},
		{"SPRING-G", "build.gradle", "version", "0.0.1-SNAPSHOT", "build.gradle:8=0.0.1-SNAPSHOT (not literal)"},
		{"SPRING-K", "build.gradle.kts", "group", "com.example", "build.gradle.kts:7=com.example (not literal)"},
	} {
		t.Run(c.dir+" "+c.path, func(t *testing.T) {
			got := read(t, specOf(c.path), files(buildFiles(t, c.dir, c.script)...)...)
			want(t, got, c.want)
			if !strings.HasSuffix(c.want, "(not literal)") && !strings.HasSuffix(c.want, "="+c.gradle) {
				t.Errorf("a literal cell %q is not what Gradle printed, %q", c.want, c.gradle)
			}
		})
	}
	want(t, read(t, specOf("dependencies.implementation"), files(buildFiles(t, "P1", "app/build.gradle")...)...), "app/build.gradle:15=33.0-jre")
}
