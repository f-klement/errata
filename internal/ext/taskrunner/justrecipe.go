package taskrunner

import "strings"

// parseRecipe is Parser::parse_recipe: a name, parameters, a variadic one
// last, a colon, dependencies, && and more, and a body.
func (p *jParser) parseRecipe(attrs map[string][]jStringLit, depth, order int) error {
	name, err := p.expect(jIdentifier)
	if err != nil {
		return err
	}
	r := &jRecipe{name: name, attrs: attrs, file: p.file, depth: depth, order: order}
	if r.params, err = p.parseParameters(); err != nil {
		return err
	}
	if _, err := p.expect(jColon); err != nil {
		return err
	}
	if err := p.parseDependencies(r); err != nil {
		return err
	}
	if err := p.expectEol(); err != nil {
		return err
	}
	if r.body, err = p.parseBody(); err != nil {
		return err
	}
	if err := p.checkRecipeAttrs(r); err != nil {
		return err
	}
	p.ast.recipes = append(p.ast.recipes, r)
	return nil
}

// parseParameters reads a recipe's parameters, a variadic one last.
func (p *jParser) parseParameters() ([]jParam, error) {
	var params []jParam
	for k := p.peek().kind; k == jIdentifier || k == jDollar; k = p.peek().kind {
		param, err := p.parseParameter(0)
		if err != nil {
			return nil, err
		}
		params = append(params, param)
	}
	k := p.peek().kind
	if k != jPlus && k != jAsterisk {
		return params, nil
	}
	p.advance()
	param, err := p.parseParameter(map[jKind]byte{jPlus: '+', jAsterisk: '*'}[k])
	if err != nil {
		return nil, err
	}
	if p.peek().kind == jIdentifier {
		return nil, p.fail(p.peek(), "a parameter follows the variadic parameter")
	}
	return append(params, param), nil
}

// checkRecipeAttrs refuses the attributes just refuses together: script
// on a recipe with a shebang, and each pair that contradicts itself.
func (p *jParser) checkRecipeAttrs(r *jRecipe) error {
	if r.shebang() && r.attrs["script"] != nil {
		return p.fail(r.name, "a recipe with a shebang may not have the script attribute")
	}
	for _, pair := range [][2]string{{"working-directory", "no-cd"}, {"exit-message", "no-exit-message"}} {
		if r.attrs[pair[0]] != nil && r.attrs[pair[1]] != nil {
			return p.fail(r.name, "a recipe may not have both the %s and the %s attributes", pair[0], pair[1])
		}
	}
	return nil
}

// has reports whether the recipe carries the attribute, given with or
// without arguments.
func (r *jRecipe) has(attr string) bool {
	_, ok := r.attrs[attr]
	return ok
}

// shebang reports whether the body's first line starts with #!.
func (r *jRecipe) shebang() bool {
	return len(r.body) > 0 && r.body[0].first != nil && strings.HasPrefix(r.body[0].first.text, "#!")
}

// script is Recipe::is_script: a shebang or the script attribute.
func (r *jRecipe) script() bool { return r.shebang() || r.has("script") }

// parseParameter is Parser::parse_parameter: $ to export it, a name, and
// = and a value for a default.
func (p *jParser) parseParameter(variadic byte) (jParam, error) {
	p.accept(jDollar)
	name, err := p.expect(jIdentifier)
	if err != nil {
		return jParam{}, err
	}
	param := jParam{name: name, variadic: variadic}
	if _, ok := p.accept(jEquals); ok {
		if param.def, err = p.parseValue(); err != nil {
			return jParam{}, err
		}
	}
	return param, nil
}

// parseDependencies reads the dependencies before and after &&, which
// must name one at least, as accept_dependency reads each.
func (p *jParser) parseDependencies(r *jRecipe) error {
	for _, subsequent := range []bool{false, true} {
		if subsequent {
			if _, ok := p.accept(jAmpAmp); !ok {
				return nil
			}
		}
		n := len(r.deps)
		for {
			dep, ok, err := p.acceptDependency()
			if err != nil {
				return err
			}
			if !ok {
				break
			}
			r.deps = append(r.deps, dep)
		}
		if subsequent && len(r.deps) == n {
			return p.unexpected()
		}
	}
	return nil
}

// acceptDependency is Parser::accept_dependency: a name, or a name and
// its arguments between parentheses.
func (p *jParser) acceptDependency() (jDep, bool, error) {
	if t, ok := p.accept(jIdentifier); ok {
		return jDep{name: t}, true, p.noModulePath(t)
	}
	if _, ok := p.accept(jParenL); !ok {
		return jDep{}, false, nil
	}
	name, err := p.expect(jIdentifier)
	if err != nil {
		return jDep{}, false, err
	}
	if err := p.noModulePath(name); err != nil {
		return jDep{}, false, err
	}
	dep := jDep{name: name}
	for {
		if _, ok := p.accept(jParenR); ok {
			return dep, true, nil
		}
		arg, err := p.parseExpression()
		if err != nil {
			return jDep{}, false, err
		}
		dep.args = append(dep.args, arg)
	}
}

// noModulePath refuses a dependency on a module's recipe, a::b, as the
// kind reads no module.
func (p *jParser) noModulePath(name jToken) error {
	if p.peek().kind == jColonColon {
		return p.fail(name, "a dependency on a module's recipe, which the kind does not read")
	}
	return nil
}

// parseBody is Parser::parse_body: the lines between an indent and its
// dedent, each of text and interpolations, the empty lines at its end
// dropped.
func (p *jParser) parseBody() ([]jLine, error) {
	if _, ok := p.accept(jIndent); !ok {
		return nil, nil
	}
	var lines []jLine
	for {
		if _, ok := p.accept(jDedent); ok {
			break
		}
		line, err := p.parseLine()
		if err != nil {
			return nil, err
		}
		lines = append(lines, line)
	}
	for len(lines) > 0 && lines[len(lines)-1].empty {
		lines = lines[:len(lines)-1]
	}
	return lines, nil
}

// parseLine reads one line of a body.
func (p *jParser) parseLine() (jLine, error) {
	line := jLine{empty: true}
	if _, ok := p.accept(jEol); ok {
		return line, nil
	}
	for {
		if _, ok := p.accept(jEol); ok || p.peek().kind == jDedent {
			return line, nil
		}
		if err := p.parseLinePart(&line); err != nil {
			return line, err
		}
	}
}

// parseLinePart reads a text or an interpolation of a body's line into
// line.
func (p *jParser) parseLinePart(line *jLine) error {
	switch t := p.peek(); t.kind {
	case jText:
		p.advance()
		if line.empty {
			line.first = &t
		}
		line.texts, line.last, line.empty = append(line.texts, t), &t, false
		return nil
	case jInterpStart:
		p.advance()
		e, err := p.parseExpression()
		if err != nil {
			return err
		}
		if _, err := p.expect(jInterpEnd); err != nil {
			return err
		}
		line.interps, line.last, line.empty = append(line.interps, e), nil, false
		return nil
	default:
		return p.unexpected()
	}
}
