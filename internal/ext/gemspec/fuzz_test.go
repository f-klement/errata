package gemspec

import (
	"encoding/json"
	"testing"

	"github.com/f-klement/errata/internal/plugin/accepttest"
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
		b := ext.Build(t, string(raw))
		if b.Error != nil {
			return
		}
		reply := ext.ExtractBuilt(t, b, wire.File{Path: "f.gemspec", Data: data})
		for _, v := range reply.Values {
			if v.Line < 1 || v.Key == nil || *v.Key != name {
				t.Fatalf("the value %s lies on line 0, or lacks its key\n%q", accepttest.JSON(v), data)
			}
		}
	})
}
