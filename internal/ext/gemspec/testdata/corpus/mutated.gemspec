# Strings the block changes in place after it assigns them, which no
# magic comment freezes.
Gem::Specification.new do |s|
  s.name = "gem"
  s.name.upcase!
  s.homepage = "https://h.example"
  s.homepage.sub!("h.", "x.")
  s.description = "d"
  s.description.concat("e")
  s.version = "1.0"
end
