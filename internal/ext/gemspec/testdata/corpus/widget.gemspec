# frozen_string_literal: true

Gem::Specification.new do |spec|
  spec.name = "widget"
  spec.version = "0.4.1"
  spec.authors = ["Ann Example", "Bo Example"]
  spec.email = ["ann@example.com"]

  spec.summary = "Widgets for the
    rest of us."
  spec.description = <<~DESC
    A longer description, which a heredoc holds.
  DESC
  spec.homepage = "https://example.com/widget"
  spec.license = "MIT"
  spec.required_ruby_version = ">= 3.1.0"

  spec.metadata["homepage_uri"] = spec.homepage
  spec.metadata["rubygems_mfa_required"] = "true"

  spec.files = Dir.glob("lib/**/*.rb") + %w[README.md LICENSE.txt]
  spec.bindir = "exe"
  spec.executables = spec.files.grep(%r{\Aexe/}) { |f| File.basename(f) }
  spec.require_paths = ["lib"]

  spec.add_dependency "rails", ">= 7.0", "< 8.1"
  spec.add_dependency "zeitwerk", "~> 2.6"
  spec.add_development_dependency "rspec", "~> 3.12"
end
