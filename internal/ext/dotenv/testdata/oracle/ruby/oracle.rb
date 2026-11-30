# The ruby oracle: it reads each file it is given as ruby's dotenv 3.2.0
# reads it (Dotenv::Environment), and prints one line of JSON for each: the
# keys it set, sorted, each [key, value with no environment, value with the
# sentinel environment] as the hex of its bytes, or why dotenv refused the
# file or skipped a line of it.
#
#   ruby oracle.rb FILE...
#
# dotenv runs each $(command) in a value with a shell. The oracle never lets
# it: it replaces the backtick dotenv calls with one that returns a sentinel
# and runs nothing, before it reads a file. Gemfile pins dotenv; the oracle
# refuses to run with another. CI never runs it: the corpora it writes are
# committed (oracle_test.go).
require "json"
require "dotenv"

PIN = "3.2.0"
abort "dotenv is #{Dotenv::VERSION}, the corpora pin #{PIN}" unless Dotenv::VERSION == PIN

Dotenv::Substitutions::Command.define_singleton_method(:`) { |_| "<command>" }

POOL = %w[A B Z K_1 FOO b].freeze

def read(path)
  Dotenv::Environment.new(path).to_h
end

# skipped is the first line LINE skips that is not blank or a comment.
def skipped(path)
  text = File.open(path, "rb:bom|utf-8", &:read).gsub(/\r\n?/, "\n")
  from = 0
  gaps = []
  text.scan(Dotenv::Parser::LINE) do
    m = Regexp.last_match
    gaps << text[from...m.begin(0)]
    from = m.end(0)
  end
  gaps << text[from..]
  gaps.join("\n").split("\n").find { |l| !l.strip.empty? && !l.strip.start_with?("#") }
end

def hexed(s)
  s.b.unpack1("H*")
end

ARGV.each do |path|
  result = {}
  begin
    if (line = skipped(path))
      raise "skipped: #{line.inspect}"
    end
    ENV.clear
    bare = read(path)
    ENV.clear
    POOL.each { |k| ENV[k] = "<#{k}>" unless bare.key?(k) }
    ENV["DOTENV_LINEBREAK_MODE"] = "legacy" unless bare.key?("DOTENV_LINEBREAK_MODE")
    sentinel = begin
      read(path)
    rescue StandardError, SyntaxError
      {}
    end
    keys = bare.keys.sort
    unless keys.empty?
      result["entries"] = keys.map do |k|
        [hexed(k), hexed(bare[k])] + (sentinel.key?(k) ? [hexed(sentinel[k])] : [])
      end
    end
  rescue StandardError, SyntaxError => e
    result["refused"] = e.message.empty? ? e.class.name : e.message
  end
  ENV.clear
  puts JSON.generate(result)
end
