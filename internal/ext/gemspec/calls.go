package gemspec

// paramEscapes are the methods that hand the block's parameter, or a
// method of it, to code the reader does not follow.
var paramEscapes = map[string]bool{
	"tap": true, "then": true, "yield_self": true, "itself": true, "method": true,
	"public_method": true, "singleton_method": true, "singleton_class": true, "dup": true, "clone": true,
}

// harmless are the methods of Gem::Specification, besides the attributes
// the reader reads and the methods that add a dependency, that a gemspec
// calls and that change no attribute the reader reads. RubyGems 3.6.7's
// files reader sets @files, which the reader does not read, and returns
// the strings of three attributes it does read, so history counts a call
// of it as a use of each (inFiles).
var harmless = map[string]bool{
	"respond_to?": true, "files": true, "metadata": true, "platform": true,
	"date": true, "rubygems_version": true, "specification_version": true,
	"installed_by_version": true, "cert_chain": true, "signing_key": true, "autorequire": true,
	"default_executable": true, "has_rdoc": true, "full_name": true,
}

// dependencyAdders are the methods that add a dependency, each its type.
// add_runtime_dependency is an alias of add_dependency.
var dependencyAdders = map[string]string{
	"add_dependency": "runtime", "add_runtime_dependency": "runtime", "add_development_dependency": "development",
}

// dependencyLists are the readers of the dependencies added so far, whose
// lists a file may change without a call the reader reads.
var dependencyLists = map[string]bool{"dependencies": true, "runtime_dependencies": true, "development_dependencies": true}

// known reports whether name is a method of the block's parameter the
// reader knows: an attribute or its singular, a dependency's adder or a
// list of them, or a harmless one.
func known(name string) bool {
	if _, ok := attributes[name]; ok {
		return true
	}
	if _, ok := singulars[name]; ok {
		return true
	}
	return dependencyAdders[name] != "" || dependencyLists[name] || harmless[name]
}

// findCalls finds every call of a method on the block's parameter in the
// block's body, #{} in it included, and refuses the parameter written
// other than as p.m or p&.m, a method it does not know, and the parameter
// between a for and its in, where the loop assigns each value to what
// the parameter's call names: for s.version in [...].
func (g *gemfile) findCalls() error {
	forHead := false
	for i := g.body; i < g.end; i++ {
		forHead = g.inForHead(i, forHead)
		if g.toks[i].kind != kIdent || g.toks[i].flags&fAfterDot != 0 || g.text(i) != g.param {
			continue
		}
		if forHead {
			return refuse(int(g.toks[i].start), "the for loop assigns its values through the block's parameter "+g.param+", which the reader does not follow")
		}
		o, err := g.call(i)
		if err != nil {
			return err
		}
		g.occs = append(g.occs, o)
	}
	return nil
}

// call reads the call on the parameter at token p.
func (g *gemfile) call(p int) (occurrence, error) {
	dot := g.next(p)
	at := int(g.toks[p].start)
	if dot < 0 || g.toks[dot].kind != kOp || !isDot(g.text(dot)) {
		return occurrence{}, refuse(at, "the block's parameter "+g.param+" is used other than to call a method on it, which could hand it to code the reader does not follow")
	}
	m := g.next(dot)
	if m < 0 || g.toks[m].kind != kIdent {
		return occurrence{}, refuse(at, g.param+". names no method the reader knows")
	}
	name := g.text(m)
	switch {
	case paramEscapes[name]:
		return occurrence{}, refuse(at, g.param+"."+name+" hands the specification to code the reader does not follow")
	case !known(name):
		return occurrence{}, refuse(at, g.param+"."+name+" is a method the reader does not know to leave the attributes alone")
	}
	return occurrence{p: p, m: m, name: name}, nil
}
