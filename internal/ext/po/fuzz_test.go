package po

import (
	"bytes"
	"encoding/json"
	"os"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/f-klement/errata/internal/extract/extracttest"
	"github.com/f-klement/errata/internal/plugin/accepttest"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// Whatever a file holds and whatever spec errata sends, the plugin replies
// with a reply errata reads, and every value lies inside its file: on a
// line from 1 to the file's last as errata counts lines (accepttest holds
// both). A file it reads is one errata can vouch for: UTF-8, without a
// byte order mark or a CR no LF follows. A message's value starts on a line
// that holds a string, and a record on one that holds msgctxt or msgid,
// with the lines a backslash at a line's end runs on to (logical). The
// seeds are the files of the oracle's corpus, and one msgfmt refused stays
// refused, and so does a seed with a lone CR. Planted break: vouch
// passing a lone CR.
func FuzzPO(f *testing.F) {
	refusedBy := msgfmtRefusals(f)
	for _, in := range inputs() {
		f.Add([]byte(in), "a", 0)
	}
	f.Add([]byte(messages), "Open", 1)
	f.Add([]byte(messages), "Language", 2)
	f.Add([]byte(header+"\nmsgid \"a\"\rmsgstr \"b\"\n"), "a", 0)
	f.Fuzz(func(t *testing.T, data []byte, name string, mode int) {
		spec := map[string]string{}
		switch mode % 3 {
		case 1:
			spec["msgid"] = name
		case 2:
			spec["header"] = name
		}
		raw, err := json.Marshal(spec)
		if err != nil {
			return
		}
		b := ext.Build(t, string(raw))
		if b.Error != nil {
			return
		}
		reply := ext.ExtractBuilt(t, b, wire.File{Path: "de.po", Data: data})
		if why, ok := refusedBy[string(data)]; ok && reply.Error == nil {
			t.Fatalf("msgfmt refuses the file (%s), and the plugin read it\n%q", why, data)
		}
		if reply.Error != nil {
			return
		}
		if !utf8.Valid(data) || bytes.HasPrefix(data, []byte("\xef\xbb\xbf")) || bytes.Count(data, []byte("\r")) != bytes.Count(data, []byte("\r\n")) {
			t.Fatalf("the file is not one errata vouches for, and was read\n%q", data)
		}
		for _, v := range reply.Values {
			line := logical(data, v.Line)
			if v.Data == nil && !strings.Contains(line, `"`) || v.Data != nil && !strings.Contains(line, "msgctxt") && !strings.Contains(line, "msgid") {
				t.Fatalf("the value %s lies on line %d, %q, which holds no string or keyword of it\n%q", accepttest.JSON(v), v.Line, line, data)
			}
		}
	})
}

// logical is line n of data, a line errata counts, with the lines a
// backslash at its end runs on to, as msgfmt reads them. A backslash before
// a CRLF runs on to nothing.
func logical(data []byte, n int) string {
	lines := strings.Split(string(data), "\n")
	line := lines[n-1]
	for i := n; i < len(lines) && strings.HasSuffix(line, "\\"); i++ {
		line = line[:len(line)-1] + lines[i]
	}
	return line
}

// msgfmtRefusals are the files of the oracle's corpus msgfmt refused, by
// their bytes, each with msgfmt's message.
func msgfmtRefusals(f *testing.F) map[string]string {
	f.Helper()
	b, err := os.ReadFile(corpusPath)
	if err != nil {
		f.Fatal(err)
	}
	var cases []extracttest.OracleCase
	if err := json.Unmarshal(b, &cases); err != nil {
		f.Fatal(err)
	}
	out := map[string]string{}
	for _, c := range cases {
		if c.Refused != "" {
			out[string(c.File())] = c.Refused
		}
	}
	return out
}
