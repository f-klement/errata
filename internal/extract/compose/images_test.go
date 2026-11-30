package compose

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"pgregory.net/rapid"

	"github.com/f-klement/errata/internal/extract/extracttest"
)

// readImages is Images' values over files, from file.
func readImages(t *testing.T, files map[string]string, file string) (string, error) {
	t.Helper()
	x, err := Images(file, 0, yamlParse)
	if err != nil {
		t.Fatal(err)
	}
	vs, err := x.Extract(t.Context(), extracttest.Repo(t, files))
	return show(vs), err
}

// Images gives the image of each service, active or not, by the services'
// names, at the line that sets it, with the service as its origin and no
// key: a variable the .env file sets filled in and literal, one it does
// not set kept as written and not literal, and a service with no image none. Planted breaks:
// the services read in the file's order; the key kept; the origin left
// off; the profile's service left out.
func TestImages(t *testing.T) {
	files := map[string]string{
		"compose.yaml": "services:\n  web:\n    image: nginx:${TAG}\n  api:\n    image: ghcr.io/org/api:${API_TAG}\n    profiles: [x]\n  worker:\n    build: .\n",
		".env":         "TAG=1.27\n",
	}
	got, err := readImages(t, files, "compose.yaml")
	if want := `=ghcr.io/org/api:${API_TAG}@compose.yaml:5! service "api"; =nginx:1.27@compose.yaml:3 service "web"`; err != nil || got != want {
		t.Errorf("got  %s, %v\nwant %s", got, err, want)
	}
}

// The override beside the file merges over it, so a service's image stands
// at the override's line; and in a project merged from two files, a lookup
// the .env file does not answer anywhere makes every image not literal,
// since the shell may change it. Planted breaks: Images reading the file
// alone; tainted passing over the images.
func TestImagesMergeTheOverride(t *testing.T) {
	files := map[string]string{
		"compose.yaml":          "services:\n  web:\n    image: nginx:1.26\n  db:\n    image: postgres:17\n",
		"compose.override.yaml": "services:\n  web:\n    image: nginx:1.27\n",
	}
	got, err := readImages(t, files, "compose.yaml")
	if want := `=postgres:17@compose.yaml:5 service "db"; =nginx:1.27@compose.override.yaml:3 service "web"`; err != nil || got != want {
		t.Errorf("got  %s, %v\nwant %s", got, err, want)
	}
	files["compose.override.yaml"] += "    environment:\n      - HOME=${HOME}\n"
	got, err = readImages(t, files, "compose.yaml")
	if want := `=postgres:17@compose.yaml:5! service "db"; =nginx:1.27@compose.override.yaml:3! service "web"`; err != nil || got != want {
		t.Errorf("got  %s, %v\nwant %s", got, err, want)
	}
}

// The image kind chooses the compose reader for a file docker compose
// finds by its name, not an override, after the Dockerfile and Helm values
// readers and before the manifest reader. Images refuses a path outside
// the repository. Planted break: Kind without its Image.
func TestImageChoice(t *testing.T) {
	if Kind.Image != &imageChoice || Kind.ImageRead == nil || imageChoice.Order != 30 {
		t.Errorf("Kind declares %+v", Kind.Image)
	}
	for file, want := range map[string]bool{"compose.yaml": true, "a/docker-compose.yml": true, "compose.override.yaml": false, "app.yaml": false} {
		if got := imageChoice.Chooses(file); got != want {
			t.Errorf("%s: %t, want %t", file, got, want)
		}
	}
	if _, err := Images("../compose.yaml", 0, yamlParse); err == nil {
		t.Error("a path outside the repository built")
	}
}

// Each image stands at the line of the last file compose merges that sets
// it, the override over the main file, and inside the file it names.
func TestPropertyImagesAtTheLastFileThatSetsThem(tt *testing.T) {
	root := tt.TempDir()
	rapid.Check(tt, func(t *rapid.T) {
		names := rapid.SliceOfNDistinct(rapid.StringMatching(`[a-z][a-z0-9]{0,4}`), 1, 5, rapid.ID[string]).Draw(t, "services")
		main := &layer{name: "compose.yaml", at: map[string]int{}}
		over := &layer{name: "compose.override.yaml", at: map[string]int{}}
		main.add("services:")
		over.add("services:")
		for _, n := range names {
			main.add("  %s:", n)
			main.at[n] = main.add("    image: %s:main", n)
			if rapid.Bool().Draw(t, n) {
				over.add("  %s:", n)
				over.at[n] = over.add("    image: %s:over", n)
			}
		}
		if len(over.at) == 0 {
			over.text.Reset()
			over.add("services: {}")
		}
		for _, l := range []*layer{main, over} {
			if err := os.WriteFile(filepath.Join(root, l.name), []byte(l.text.String()), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		x, err := Images("compose.yaml", 0, yamlParse)
		if err != nil {
			t.Fatal(err)
		}
		vs, err := x.Extract(tt.Context(), root)
		if err != nil {
			t.Fatal(err)
		}
		insideFiles(t, vs, map[string]string{main.name: main.text.String(), over.name: over.text.String()})
		if len(vs) != len(names) {
			t.Fatalf("%d images of %d services", len(vs), len(names))
		}
		for _, v := range vs {
			n := strings.TrimSuffix(strings.TrimPrefix(v.Origin, `service "`), `"`)
			if got, want := fmt.Sprintf("%s:%d", v.At.File, v.At.Line), winner(n, main, over); got != want {
				t.Fatalf("%s at %s, want %s\n%s---\n%s", n, got, want, main.text.String(), over.text.String())
			}
		}
	})
}

// Images reads any project without a panic, and every image lies inside
// the file it names.
func FuzzComposeImages(f *testing.F) {
	f.Add("services:\n  web:\n    image: w:${T}\n    extends: {file: base.yaml, service: b}\n", "services:\n  web:\n    image: o\n", "services:\n  b:\n    image: b\n", "T=1\n")
	f.Add("include: [base.yaml]\nservices:\n  web:\n    build: .\n", "", "services:\n  b: {image: b}\n", "")
	f.Fuzz(func(t *testing.T, mainFile, over, base, env string) {
		x, err := Images("compose.yaml", 1<<16, yamlParse)
		if err != nil {
			t.Fatal(err)
		}
		files := map[string]string{"compose.yaml": mainFile, "compose.override.yaml": over, "base.yaml": base, ".env": env}
		root := t.TempDir()
		for name, body := range files {
			if err := os.WriteFile(filepath.Join(root, name), []byte(body), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		vs, err := x.Extract(t.Context(), root)
		if err != nil {
			return
		}
		insideFiles(t, vs, files)
	})
}
