package pythondeps

import (
	"bytes"
	"encoding/json"
	"testing"

	"github.com/f-klement/errata/internal/plugin/accepttest"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// fuzzRead reads the package name over data as the file file and checks
// each value: errata takes it (ext), and it lies on a line of the file, not
// at line 0 and not past the last.
func fuzzRead(t *testing.T, file, name string, data []byte) {
	t.Helper()
	b := ext.Build(t, `{"name":`+quoteJSON(name)+`}`)
	if b.Error != nil {
		return
	}
	files := []wire.File{{Path: file, Data: data}}
	for _, v := range ext.ExtractBuilt(t, b, files...).Values {
		checkInsideItsFile(t, v, files)
	}
}

// quoteJSON is s as a JSON string.
func quoteJSON(s string) string {
	out, _ := json.Marshal(s)
	return string(out)
}

// checkInsideItsFile fails the test unless v lies on a line of its file:
// from 1 to the line the file's last byte is on.
func checkInsideItsFile(t tb, v wire.Value, files []wire.File) {
	t.Helper()
	data := accepttest.Data(files, v)
	last := bytes.Count(data, []byte("\n")) + 1
	if v.Line < 1 || v.Line > last {
		t.Fatalf("the value %q is at %s:%d, outside the file's %d lines", *v.Text, v.File, v.Line, last)
	}
}

func FuzzPipfile(f *testing.F) {
	f.Add([]byte("[packages]\nnumpy = \">=1.26\"\n[dev-packages]\nNumPy = {version = \"1.2\", git = \"x\"}\n"), "numpy")
	f.Add([]byte("[packages]\n\"zope.interface\" = \"*\"\n"), "zope-interface")
	f.Fuzz(func(t *testing.T, data []byte, name string) { fuzzRead(t, "Pipfile", name, data) })
}

func FuzzPipfileLock(f *testing.F) {
	f.Add([]byte("{\"_meta\": {\"pipfile-spec\": 6},\n\"default\": {\"numpy\": {\"version\": \"==1.26.4\"}},\n\"develop\": {\"numpy\": {\"git\": \"x\"}}}\n"), "numpy")
	f.Fuzz(func(t *testing.T, data []byte, name string) { fuzzRead(t, "Pipfile.lock", name, data) })
}

func FuzzEnvironment(f *testing.F) {
	f.Add([]byte("dependencies:\n  - conda-forge::numpy=1.26\n  - numpy >=1,<2|3\n  - pip:\n      - numpy>=1 # c\n      - -r x.txt\n"), "numpy")
	f.Add([]byte("dependencies:\n  - &a numpy=1\n  - *a\n  - {pip: [numpy]}\n"), "numpy")
	f.Fuzz(func(t *testing.T, data []byte, name string) { fuzzRead(t, "environment.yml", name, data) })
}

func FuzzPixi(f *testing.F) {
	f.Add([]byte("[dependencies]\nnumpy = \"=1.26\"\n[pypi-dependencies]\nnumpy = {version = \">=1\", extras = [\"x\"]}\n"), "numpy")
	f.Fuzz(func(t *testing.T, data []byte, name string) { fuzzRead(t, "pixi.toml", name, data) })
}

func FuzzPixiLock(f *testing.F) {
	f.Add([]byte("version: 6\npackages:\n- conda: https://c/linux-64/numpy-1.26.4-py_0.conda\n- pypi: https://p/numpy.whl\n  name: numpy\n  version: 1.26.4\n"), "numpy")
	f.Fuzz(func(t *testing.T, data []byte, name string) { fuzzRead(t, "pixi.lock", name, data) })
}

func FuzzPDMLock(f *testing.F) {
	f.Add([]byte("[metadata]\nlock_version = \"4.5.0\"\n[[package]]\nname = \"numpy\"\nversion = \"1.26.4\"\n"), "numpy")
	f.Fuzz(func(t *testing.T, data []byte, name string) { fuzzRead(t, "pdm.lock", name, data) })
}

func FuzzSetupCfg(f *testing.F) {
	f.Add([]byte("[DEFAULT]\nv = 1\n[options]\ninstall-requires =\n    numpy>=1\n\n    # c\n    numpy (>=%(v)s)\n[options.extras_require]\nx = numpy; scipy\n"), "numpy")
	f.Fuzz(func(t *testing.T, data []byte, name string) { fuzzRead(t, "setup.cfg", name, data) })
}
