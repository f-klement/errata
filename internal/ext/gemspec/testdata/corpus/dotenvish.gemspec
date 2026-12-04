Gem::Specification.new "dotenvish", "3.2.0" do |gem|
  gem.authors = ["Ann Example"]
  gem.email = ["ann@example.com"]
  gem.description = gem.summary = "Loads environment variables from `.env`."
  gem.homepage = "https://example.com/dotenvish"
  gem.license = "MIT"

  gem.files = Dir["README.md", "LICENSE", "lib/**/*", "bin/*"]
  gem.executables = gem.files.grep(%r{^bin/}).map { |f| File.basename(f) }

  gem.add_development_dependency "rake"
  gem.add_development_dependency "rspec"

  gem.required_ruby_version = ">= 3.0"

  gem.metadata = {
    "changelog_uri" => "https://example.com/dotenvish/releases"
  }
end
