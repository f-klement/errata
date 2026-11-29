package cfn

// pseudoParameters are the names a Ref may give that a template does not
// declare: CloudFormation's pseudo parameters.
var pseudoParameters = []string{
	"AWS::AccountId", "AWS::NotificationARNs", "AWS::NoValue", "AWS::Partition",
	"AWS::Region", "AWS::StackId", "AWS::StackName", "AWS::URLSuffix",
}

// names lists the names the spec's names field asks for, each a value at
// the line it is written on, keyed by where it stands.
func (w *walk) names() {
	switch w.s.names {
	case "targets":
		w.targets()
	case "defined_conditions":
		w.sectionKeys("Conditions")
	case "conditions":
		w.namedConditions("Resources")
		w.namedConditions("Outputs")
		w.scanTop()
	default:
		w.scanTop()
	}
}

// targets lists what a Ref and a GetAtt may name: the template's
// parameters and resources, then the pseudo parameters, which the file as
// a whole declares, at line 0.
func (w *walk) targets() {
	w.sectionKeys("Parameters")
	w.sectionKeys("Resources")
	for _, p := range pseudoParameters {
		w.add(&node{}, p, true, along{file: w.d.file, keyless: true})
	}
}

// sectionKeys lists the keys of the template's section sec, each keyed by
// sec. A loop of the language extensions declares names only its items
// say, so its key is no name.
func (w *walk) sectionKeys(sec string) {
	n, _ := child(w.d.root, sec)
	if n == nil || n.kind != mappingNode || n.tag != "" {
		return
	}
	for _, m := range members(n) {
		if w.visit(m.key) && !isForEach(m.key) {
			w.add(m.key, m.key.text, scalarLiteral(m.key), along{file: w.d.file, key: sec})
		}
	}
}

// namedConditions lists the condition each entry of the section sec names
// with its Condition key.
func (w *walk) namedConditions(sec string) {
	n, _ := child(w.d.root, sec)
	if n == nil || n.kind != mappingNode || n.tag != "" {
		return
	}
	for _, m := range members(n) {
		if c := field(m.val, "Condition"); c != nil && w.visit(c) {
			w.name(c, "Condition", scanAt{forEach: isForEach(m.key)})
		}
	}
}

// scanAt is where a scan stands: inside the Conditions section, where
// {Condition: name} names a condition, and inside a loop of the language
// extensions, where a name may be the loop's identifier.
type scanAt struct {
	conditions bool
	forEach    bool
}

// scanTop scans each section of the template but Description and
// Metadata, which CloudFormation does not evaluate.
func (w *walk) scanTop() {
	for _, m := range members(w.d.root) {
		if m.key.text != "Description" && m.key.text != "Metadata" {
			w.scan(m.val, scanAt{conditions: m.key.text == "Conditions"})
		}
	}
}

// scan lists the names each function in n calls with, as the spec's
// names field asks, and goes on into n's values and items.
func (w *walk) scan(n *node, at scanAt) {
	if !w.visit(n) || w.err != nil {
		return
	}
	fn, arg := intrinsicOf(n)
	w.called(fn, arg, at)
	for i, v := range n.vals {
		next := at
		next.forEach = at.forEach || n.kind == mappingNode && isForEach(n.keys[i])
		w.scan(v, next)
	}
}

// called lists the name the function fn names with arg, when it is one
// the spec lists: a Ref's and a GetAtt's for refs, an If's and a
// Condition's for conditions.
func (w *walk) called(fn string, arg *node, at scanAt) {
	var n *node
	switch w.s.names {
	case "refs":
		n = refNamed(fn, arg)
	case "conditions":
		n = conditionNamed(fn, arg, at)
	}
	if n != nil {
		w.name(n, fn, at)
	}
}

// refNamed is the name a Ref or a GetAtt of arg names, or nil for any
// other function.
func refNamed(fn string, arg *node) *node {
	switch fn {
	case "Ref":
		return arg
	case "Fn::GetAtt":
		return getAttTarget(arg)
	}
	return nil
}

// conditionNamed is the condition an If of arg names, or a Condition of
// arg inside the Conditions section; nil for any other function.
func conditionNamed(fn string, arg *node, at scanAt) *node {
	switch {
	case fn == "Fn::If" && arg.kind == sequenceNode && len(arg.vals) > 0:
		return arg.vals[0]
	case fn == "Condition" && at.conditions:
		return arg
	}
	return nil
}

// getAttTarget is the resource a GetAtt of arg names: the part before the
// first dot of Resource.Attribute, or the first of [Resource, Attribute].
// An argument of another shape is itself, which is not literal.
func getAttTarget(arg *node) *node {
	if arg.kind == sequenceNode && arg.tag == "" && len(arg.vals) > 0 {
		return arg.vals[0]
	}
	if arg.kind != scalarNode {
		return arg
	}
	t := *arg
	for i := 0; i < len(t.text); i++ {
		if t.text[i] == '.' {
			t.text = t.text[:i]
			break
		}
	}
	return &t
}

// name lists n, a name a function or a key calls with, keyed by key:
// literal when the file writes it as text and it is no loop's identifier.
// A template with a transform makes names it does not declare, so a Ref
// there to a name it does not declare is not literal either.
func (w *walk) name(n *node, key string, at scanAt) {
	text, lit := literalText(n)
	if !lit {
		text = render(n, true)
	}
	undeclared := w.d.transform && w.s.names == "refs" && !w.declared(text)
	lit = lit && !at.forEach && !undeclared
	w.add(n, text, lit, along{file: w.d.file, key: key})
}

// declared reports whether the template declares name as a parameter or a
// resource, or it is a pseudo parameter.
func (w *walk) declared(name string) bool {
	for _, p := range pseudoParameters {
		if p == name {
			return true
		}
	}
	return field(w.d.root, "Parameters", name) != nil || field(w.d.root, "Resources", name) != nil
}
