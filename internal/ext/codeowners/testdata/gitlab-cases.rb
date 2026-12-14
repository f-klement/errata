# Writes testdata/gitlab-cases.json: CODEOWNERS files, paths and required
# flags, each with the owners GitLab's own parser gives the path. From the
# repository's root, with ARGV[0] the directory ee/lib/gitlab/code_owners of
# a gitlab-org/gitlab checkout at 2c21494d:
#
#   ruby internal/ext/codeowners/testdata/gitlab-cases.rb <dir> >internal/ext/codeowners/testdata/gitlab-cases.json
#
# It loads GitLab's file.rb, section_parser.rb, section.rb, entry.rb,
# pattern_index.rb, reference_extractor.rb, error.rb and errors.rb, and
# stubs what they take from Rails: ActiveSupport's blank?, presence and
# singularize, StrongMemoize, and the constants of Namespace, Gitlab::Access
# and Gitlab::PathRegex, copied from GitLab at the same commit. The cases
# are seeded, so a run writes the same file.
require 'json'

SRC = ARGV.fetch(0)

class Object; def blank?; respond_to?(:empty?) ? empty? : !self; end; def present?; !blank?; end; def presence; present? ? self : nil; end; end
class String; def blank?; /\A[[:space:]]*\z/.match?(self); end; alias starts_with? start_with?; def singularize; sub(/s\z/i, ""); end; end
class NilClass; def blank?; true; end; end
class Module; def delegate(*ms, to:); ms.each { |m| define_method(m) { |*a, &b| send(to).send(m, *a, &b) } }; end; end
module Gitlab; module Utils; module StrongMemoize
  def self.included(b); b.extend(CM); end
  module CM; def strong_memoize_attr(n); m = instance_method(n); define_method(n) { (@__sm ||= {}).fetch(n) { @__sm[n] = m.bind(self).call } }; end; end
  def strong_memoize(n); (@__sm ||= {}).fetch(n) { @__sm[n] = yield }; end
end; end; end
class Namespace; NUMBER_OF_ANCESTORS_ALLOWED = 20; URL_MAX_LENGTH = 255; end
module Gitlab; module Access; DEVELOPER = 30; MAINTAINER = 40; OWNER = 50; end; end
class User; def self.reference_prefix; '@'; end; end
# lib/gitlab/path_regex.rb at 2c21494d, the parts NAME_REGEXP uses.
module Gitlab; module PathRegex
  PATH_START_CHAR = '[a-zA-Z0-9_\.]'
  PATH_REGEX_STR = PATH_START_CHAR + '[a-zA-Z0-9_\-\.]' + "{0,#{Namespace::URL_MAX_LENGTH - 1}}"
  NAMESPACE_FORMAT_REGEX_JS = PATH_REGEX_STR + '[a-zA-Z0-9_\-]|[a-zA-Z0-9_]'
  NO_SUFFIX_REGEX = /(?<!\.git|\.atom)/
  NAMESPACE_FORMAT_REGEX = /(?:#{NAMESPACE_FORMAT_REGEX_JS})#{NO_SUFFIX_REGEX}/
  FULL_NAMESPACE_FORMAT_REGEX = %r{(#{NAMESPACE_FORMAT_REGEX}/){,#{Namespace::NUMBER_OF_ANCESTORS_ALLOWED}}#{NAMESPACE_FORMAT_REGEX}}
end; end
%w[error errors section section_parser entry pattern_index reference_extractor file].each { |f| load File.join(SRC, "#{f}.rb") }
Blob = Struct.new(:data, :path) do; def binary?; false; end; def repository; nil; end; end

def kase(text, path, required) = {'text' => text, 'path' => path, 'required' => required}

# Named forms: sections, defaults, ^, [n], duplicates, \#, \ , !, **, roles,
# emails and owners GitLab takes nothing from.
def named(n, r)
  heads = ['[A]', '[a]', '^[A]', '[A][2]', '^[B][0] @d', '[B] @x @@owner', '[ ]', '[', '^[', '[A', '[A] x@y.com', '[codeowners]', '[Codeowners] @c', '[B]', '^[b]', '[A]b.txt @q', '[A] @a, @b', '[C][x] @z', '[]']
  pats = ['*', 'docs/', '/docs/', 'docs', '/docs', '*.md', '**/x', 'docs/**', '!docs/a.md', '!*.md', '\#x', '#x', 'a\ b', 'a\\', '/', '//', '[ab].md', '{a,b}', 'Docs/', '.gitlab/', 'docs/*', '/docs/*/', '**', 'x', '/x', 'docs/b/', 'b/', '*/c.md', 'docs/b/c.md', '/**/c.md', '\*', 'a\  b', 'docs\/a.md', 'a?b', '.git*', '!docs/']
  owns = ['', '@a', '@a/b', '@@maintainer', '@@Developers', '@@owners', 'x@y.com', '@a.git', 'nobody', '#c', '@a # c @b', '@b @a @b', '@A', 'x@y.com @x@y.com', '@a,@b', '@-a', '@a.', '@a/b.atom', '@@maintainer@x', 'user@example.co.uk @z']
  paths = ['docs/a.md', 'docs/b/c.md', 'Docs/a.md', 'a b', '#x', 'x', '.gitlab/CODEOWNERS', 'src/a.go', 'docs/', 'docs/b/', 'b/c.md', 'a  b', '*', 'ab', 'a?b', '.github/x', 'docs']
  n.times.map do
    lines = (1 + r.rand(8)).times.map do
      case r.rand(10)
      when 0, 1 then heads.sample(random: r)
      when 2 then ['', '# c', '  '].sample(random: r)
      else
        o = owns.sample(random: r)
        p = pats.sample(random: r)
        o.empty? ? p : p + ["\t", ' ', '   '].sample(random: r) + o
      end
    end
    kase(lines.join("\n") + "\n", paths.sample(random: r), r.rand(4) == 0)
  end
end

# Lines of random characters and pieces.
def noise(n, r)
  al = "[]^@ \t#!*/\\?.{}-_abAB1".chars + ['@a', '@@owner', 'x@y.z', 'docs/', '**/', '[A]', '^[a]', '\\ ', ' @b']
  n.times.map do
    lines = (1 + r.rand(6)).times.map { r.rand(10).times.map { al.sample(random: r) }.join }
    path = (1 + r.rand(3)).times.map { (1 + r.rand(3)).times.map { "ab.#! ".chars.sample(random: r) }.join }.join('/')
    path += '/' if r.rand(5) == 0
    kase(lines.join("\n"), path, r.rand(4) == 0)
  end
end

# Patterns composed of segments, classes and escapes, under optional and
# approval headers.
def composed(n, r)
  segs = ['a', 'b', '.a', '*', '**', '?', '[ab]', '[!a]', '\\*', 'a\\ b', 'a*', '*b', '[a-b]', '\\a', '#a', '\\#a', '[]', '[a', 'a]', '{a,b}']
  psegs = ['a', 'b', '.a', 'a b', '*', 'ab', '#a', 'a]', '[a', '{a,b}', 'A']
  owners = ['@a', '@b/c', '@@maintainers', '@@Owner', 'x@y.z', '@a.git', 'nobody', '#x @c', '@a@b', '@@developer@', 'e@x.y.', '@a,']
  heads = ['[S]', '[s]', '^[S]', '^[T][1]', '[T][2] @t', '[S] @d1 @d2', '[U] x@y.z', '[', '^[x', '[codeowners]', '[V]junk @v', '[ ] @w']
  n.times.map do
    lines = (1 + r.rand(10)).times.map do
      next heads.sample(random: r) if r.rand(5) == 0
      pat = (1 + r.rand(3)).times.map { segs.sample(random: r) }.join('/')
      pat = '/' + pat if r.rand(2) == 0
      pat += '/' if r.rand(4) == 0
      pat = '!' + pat if r.rand(8) == 0
      pat = '*' if r.rand(15) == 0
      ([pat] + r.rand(3).times.map { owners.sample(random: r) }).join([' ', "\t", '  '].sample(random: r))
    end
    path = (1 + r.rand(3)).times.map { psegs.sample(random: r) }.join('/')
    path += '/' if r.rand(6) == 0
    kase(lines.join("\n") + (r.rand(2) == 0 ? "\n" : ''), path, r.rand(3) == 0)
  end
end

# The bounds of each pattern GitLab scans owners with, a character inside
# and outside each end of a range, and section names Unicode folds.
def bounds
  owners = [
    'a' * 100 + '@x.io', 'a' * 101 + '@x.io', 'é' * 100 + '@x.io', 'é' * 101 + '@x.io',
    'a@' + 'b' * 255, 'a@' + 'b' * 256, 'a@' + 'b' * 254 + '-', 'a@' + 'é' * 254 + 'b', 'a@' + 'é' * 255 + 'b',
    'a@b.c-', 'a@b-', 'a@@b.c', 'foo@bar.com,', 'a@b@c', 'x@a', '@a@b.c',
    '@' + 'a' * 256, '@' + 'a' * 257, '@' + 'a' * 255 + '.', '@' + 'a' * 255 + '-', '@' + 'a' * 256 + '.b',
    '@' + (['g'] * 21).join('/'), '@' + (['g'] * 22).join('/'), '@' + (['g'] * 20).join('/') + '/', '@' + (['g'] * 21).join('/') + '.git',
    '@a.git', '@a.atom', '@a.gitx', '@a.atomx', '@g/a.atom/b', '@g/a.git/b', '@a.b.git/c', '@ab.atom', '@a.at', '@a-', '@a.', '@-a', '@.a', '@.',
    '@@OwnerS', '@@MAINTAINERS', '@@developers', '@@ownerss', '@@owner,', "@@Developer\t@x", '@@owners@x', 'x@@owner', '@@@owner', '@@ownerS @@Owner'
  ]
  near = ['a', 'z', 'A', 'Z', '0', '9', '_', '`', '{', '@', '[', '/', ':', '.', '-', '^', '~', '+', '\\', 'é']
  near.each do |c|
    owners += ["@#{c}", "@#{c}x", "@x#{c}", "@x#{c}y", "#{c}@b", "#{c}@b.c", "a@b#{c}", "#{c}@@owner", "@@owner#{c}"]
  end
  out = owners.map { |o| kase("* #{o}\n", 'a', false) }
  near.each do |c|
    out << kase("[S] @a#{c}x @b\nx\n", 'x', false)
    out << kase("[S][#{c}] @a\nx\n", 'x', false)
    out << kase("[S][ 1#{c}] @a\nx\n", 'x', false)
  end
  ['[É]', '[ǅ]', '[K]', '[σ]', '[ſ]'].zip(['[é]', '[ǆ]', "[\u212A]", '[ς]', '[s]']).each do |a, b|
    out << kase("#{a}\nx @a\n#{b}\nx @b\n", 'x', false)
  end
  out
end

cases = named(2000, Random.new(1)) + noise(3000, Random.new(2)) + composed(3000, Random.new(3)) + bounds
rows = cases.map do |c|
  f = Gitlab::CodeOwners::File.new(Blob.new(c['text'], 'CODEOWNERS'))
  cells = []
  f.entries_for_path(c['path']).each do |e|
    next if c['required'] && f.optional_section?(e.section)
    Gitlab::CodeOwners::ReferenceExtractor.new(e.owner_line).raw_references.each { |r| cells << "#{r}|#{e.section}" }
  end
  [c['text'], c['path'], c['required'], cells]
end
puts JSON.generate({'gitlab' => '2c21494d', 'ruby' => RUBY_VERSION, 'cases' => rows})
