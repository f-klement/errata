//go:build ignore

// Command caddy.go answers the Caddy cases of the webserver differential
// (oracle_test.go) with caddyfile.Parse, the parser of the caddy in the
// official image, which caddy adapt prints too little of to compare
// tokens: for each case under <cases>/caddy it writes answer, Parse's
// error or every server block's keys and segments, each token with its
// text, file and line. It runs in a module of its own, so errata's go.mod
// never holds Caddy; the version is the caddy line's of ci/job-images.txt:
//
//	mod=$(mktemp -d); cp internal/ext/webserver/testdata/oracle/caddy.go "$mod"
//	(cd "$mod" && go mod init oracle && go get github.com/caddyserver/caddy/v2@v<version> && go build -o oracle caddy.go)
//	mkdir -p /tmp/webserver-oracle && (cd /tmp/webserver-oracle && "$mod/oracle" <cases>)
//
// Each case is copied to /tmp/webserver-oracle, the path its absolute
// imports name, and parsed there under only the environment its case
// file lists, as run.sh runs caddy adapt. It must start there: Caddy
// takes the working directory once, when the program starts (FastAbs),
// and resolves a relative import against it.
package main

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/caddyserver/caddy/v2/caddyconfig/caddyfile"
)

const root = "/tmp/webserver-oracle"

// cp is the cp that copies a case's files, found before a case's
// environment takes PATH away.
var cp string

type tok struct {
	Text   string `json:"text"`
	File   string `json:"file"`
	Line   int    `json:"line"`
	Quoted bool   `json:"quoted,omitempty"`
}

type block struct {
	Keys     []tok   `json:"keys"`
	Segments [][]tok `json:"segments"`
	Named    bool    `json:"named,omitempty"`
}

type answer struct {
	Error  string  `json:"error,omitempty"`
	Blocks []block `json:"blocks"`
}

func main() {
	if len(os.Args) != 2 {
		fmt.Fprintln(os.Stderr, "usage: go run caddy.go <cases>")
		os.Exit(2)
	}
	dirs, err := filepath.Glob(filepath.Join(os.Args[1], "caddy", "*"))
	if err != nil || len(dirs) == 0 {
		fmt.Fprintln(os.Stderr, "caddy.go: no case under", os.Args[1])
		os.Exit(2)
	}
	if wd, _ := os.Getwd(); wd != root {
		fmt.Fprintln(os.Stderr, "caddy.go: start it in", root+", where Caddy resolves relative imports, not in", wd)
		os.Exit(2)
	}
	if cp, err = exec.LookPath("cp"); err != nil {
		fmt.Fprintln(os.Stderr, "caddy.go:", err)
		os.Exit(2)
	}
	for _, dir := range dirs {
		if err := run(dir); err != nil {
			fmt.Fprintln(os.Stderr, "caddy.go:", dir+":", err)
			os.Exit(1)
		}
	}
	fmt.Printf("caddy.go: caddyfile.Parse answered %d cases\n", len(dirs))
}

// run answers the case in dir.
func run(dir string) error {
	dir, err := filepath.Abs(dir)
	if err != nil {
		return err
	}
	c, err := os.ReadFile(filepath.Join(dir, "case"))
	if err != nil {
		return err
	}
	var entry string
	os.Clearenv()
	for _, line := range strings.Split(string(c), "\n") {
		k, v, _ := strings.Cut(line, " ")
		switch k {
		case "entry":
			entry = v
		case "env":
			name, value, _ := strings.Cut(v, "=")
			os.Setenv(name, value)
		}
	}
	old, err := os.ReadDir(root)
	if err != nil {
		return err
	}
	for _, e := range old {
		if err := os.RemoveAll(filepath.Join(root, e.Name())); err != nil {
			return err
		}
	}
	if err := exec.Command(cp, "-R", filepath.Join(dir, "files")+"/.", root+"/").Run(); err != nil {
		return err
	}
	data, err := os.ReadFile(entry)
	if err != nil {
		return err
	}
	out, err := json.Marshal(parse(entry, data))
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, "answer"), append(out, '\n'), 0o644)
}

// parse is Parse's answer for the file name holding data.
func parse(name string, data []byte) (a answer) {
	defer func() {
		if r := recover(); r != nil {
			a = answer{Error: fmt.Sprint("panic: ", r)}
		}
	}()
	blocks, err := caddyfile.Parse(name, data)
	if err != nil {
		return answer{Error: err.Error()}
	}
	for _, b := range blocks {
		out := block{Keys: toks(b.Keys), Named: b.IsNamedRoute}
		for _, s := range b.Segments {
			out.Segments = append(out.Segments, toks(s))
		}
		a.Blocks = append(a.Blocks, out)
	}
	return a
}

func toks(ts []caddyfile.Token) []tok {
	out := []tok{}
	for _, t := range ts {
		out = append(out, tok{Text: t.Text, File: t.File, Line: t.Line, Quoted: t.Quoted()})
	}
	return out
}
