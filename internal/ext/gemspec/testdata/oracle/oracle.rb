# The oracle of the gemspec reader's corpus: for each file named on the
# command line, one line of JSON with what RubyGems' own loader stores,
# Gem::Specification.load as `gem build` and Bundler call it. An entry is
# ["attr", name, values...] for each attribute the reader reads, and
# ["dep", name, type, requirements...] for each dependency in the order the
# file adds them. A file the loader rejects is {"refused": ...}.
#
# A gemspec is code that runs in this process, so the oracle vouches only
# for an input that does not write to stdout, exit or replace what the
# oracle reads with. An input that prints a line or exits can forge or
# drop its own line, and a pair of them can shift a corpus unseen.
require "json"
require "stringio"

ATTRS = %w[
  name email homepage bindir post_install_message description summary version
  required_ruby_version required_rubygems_version authors licenses executables
  extensions extra_rdoc_files rdoc_options require_paths test_files requirements
].freeze

# A file may assign a constant the oracle reads its values with, as
# rescue => ::String does, so the oracle holds its own references, taken
# before the file loads.
REAL = { string: String, array: Array, requirement: Gem::Requirement, json: JSON }.freeze

def values(v)
  case v
  when nil then []
  when REAL[:requirement] then v.requirements.map { |op, ver| "#{op} #{ver}" }
  when REAL[:array] then v.map { |e| e.is_a?(REAL[:string]) ? e : "<#{e.class}>" }
  when REAL[:string] then [v]
  else [v.to_s]
  end
end

def entries(spec)
  out = ATTRS.map { |a| ["attr", a, *values(spec.instance_variable_get("@#{a}"))] }
  spec.dependencies.each do |d|
    out << ["dep", d.name, d.type.to_s, *d.requirement.requirements.map { |op, v| "#{op} #{v}" }]
  end
  out
end

ARGV.each do |path|
  err = StringIO.new
  saved, $stderr = $stderr, err
  spec = begin
    Gem::Specification.load(path)
  ensure
    $stderr = saved
  end
  if spec
    puts REAL[:json].generate({ "entries" => entries(spec) })
  else
    # RubyGems may warn before it refuses, as it does of a requirement
    # written twice, so the reason is the line that says the file is
    # invalid, or else the last one.
    lines = err.string.lines
    reason = lines.find { |l| l.start_with?("Invalid gemspec") } || lines.last
    puts REAL[:json].generate({ "refused" => reason.to_s.sub(path, "f.gemspec").strip })
  end
end
