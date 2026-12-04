# -*- encoding: utf-8 -*-
# stub: unf_ext 0.0.7.7 ruby lib

Gem::Specification.new do |s|
  s.name = "unf_ext".freeze
  s.version = "0.0.7.7".freeze

  s.required_rubygems_version = Gem::Requirement.new(">= 0".freeze) if s.respond_to? :required_rubygems_version=
  s.require_paths = ["lib".freeze]
  s.authors = ["Takeru Ohta".freeze, "Akinori MUSHA".freeze]
  s.date = "2025-02-12"
  s.description = "Unicode Normalization Form support library for CRuby".freeze
  s.email = ["knu@idaemons.org".freeze]
  s.extra_rdoc_files = ["LICENSE.txt".freeze, "README.md".freeze]
  s.files = [".document".freeze, ".gitignore".freeze, ".travis.yml".freeze, "CHANGELOG.md".freeze, "Gemfile".freeze, "LICENSE.txt".freeze, "README.md".freeze, "Rakefile".freeze, "ext/unf_ext/extconf.rb".freeze, "ext/unf_ext/unf.cc".freeze, "ext/unf_ext/unf/normalizer.hh".freeze, "ext/unf_ext/unf/table.hh".freeze, "ext/unf_ext/unf/trie/char_stream.hh".freeze, "ext/unf_ext/unf/trie/node.hh".freeze, "ext/unf_ext/unf/trie/searcher.hh".freeze, "ext/unf_ext/unf/util.hh".freeze, "lib/unf_ext.rb".freeze, "lib/unf_ext/version.rb".freeze, "metadata.yml".freeze, "test/helper.rb".freeze, "test/normalization-test.txt".freeze, "test/test_unf_ext.rb".freeze, "unf_ext.gemspec".freeze]
  s.homepage = "https://github.com/knu/ruby-unf_ext".freeze
  s.licenses = ["MIT".freeze]
  s.rubygems_version = "3.6.3".freeze
  s.summary = "Unicode Normalization Form support library for CRuby".freeze
  s.test_files = ["test/test_unf_ext.rb".freeze]

  s.specification_version = 4

  s.add_development_dependency(%q<rake>.freeze, [">= 0.9.2.2".freeze])
  s.add_development_dependency(%q<test-unit>.freeze, [">= 0".freeze])
  s.add_development_dependency(%q<rdoc>.freeze, ["> 2.4.2".freeze])
  s.add_development_dependency(%q<bundler>.freeze, [">= 1.2".freeze])
  s.add_development_dependency(%q<rake-compiler>.freeze, [">= 0.7.9".freeze])
  s.add_development_dependency(%q<rake-compiler-dock>.freeze, [">= 1.0.1".freeze])
end
