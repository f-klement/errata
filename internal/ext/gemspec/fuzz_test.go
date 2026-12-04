package gemspec

import (
	"encoding/json"
	"testing"

	"github.com/f-klement/errata/internal/extract/core/lineend"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// Whatever a file holds and whatever spec errata sends, the plugin replies
// with a reply errata reads, and every value lies inside its file: on a
// line from 1 to the file's last as errata counts lines, with its text, the
// spec's attribute or dependency as its key, and the request's path.
func FuzzGemspec(f *testing.F) {
	f.Add([]byte(block(`s.version = "1.2.3"`)), "version", false)
	f.Add([]byte(block("s.add_dependency \"rails\", \"~> 7.1\"\n  s.add_development_dependency 'rails'")), "rails", true)
	f.Add([]byte("# frozen_string_literal: true\r\nGem::Specification.new \"x\", \"1\" do |gem|\r\n  gem.summary = \" a-\n b \"\r\nend\r\n"), "summary", false)
	f.Add([]byte(block("s.description = <<~A + <<-'B'\n  #{x}\nA\n  b\n  B\ns.authors = %w[a\\ b c]")), "authors", false)
	f.Add([]byte(block("s.name = \"\\u{41 42}\\x\" if x\n=begin\n=end\n__END__\n")), "name", false)
	f.Add([]byte("\xef\xbb\xbfGem::Specification.new { |s| s.required_ruby_version = Gem::Requirement.new([\">= 2\", \"< 4\"]) }"), "required_ruby_version", false)
	f.Fuzz(func(t *testing.T, data []byte, name string, dependency bool) {
		member := "attribute"
		if dependency {
			member = "dependency"
		}
		raw, err := json.Marshal(map[string]string{member: name})
		if err != nil {
			return
		}
		b := buildOne(t, string(raw))
		if b.Error != nil {
			return
		}
		out := respond(t, wire.ExtractRequest{Protocol: 1, Op: wire.OpExtract, Spec: b.Spec, Files: []wire.File{{Path: "f.gemspec", Data: data}}, Values: map[string][]wire.Value{}, MaxBytes: 32 << 20})
		var reply wire.ExtractReply
		if err := wire.Decode(out, &reply); err != nil {
			t.Fatalf("errata refuses the reply %s: %v", out, err)
		}
		last := len(lineend.Starts(data))
		for _, v := range reply.Values {
			if v.File != "f.gemspec" || v.Line < 1 || v.Line > last || v.Text == nil || v.Key == nil || *v.Key != name {
				t.Fatalf("the value %s lies outside f.gemspec of %d lines, or lacks its text or key\n%q", mustJSON(v), last, data)
			}
		}
	})
}

func mustJSON(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}
