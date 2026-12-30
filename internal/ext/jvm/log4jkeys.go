package jvm

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
)

// propSet is keys of a Log4j properties file, by what is left of each key
// once its component's prefix is taken off, as PropertiesUtil hands them
// to PropertiesConfigurationBuilder (Log4j 2.25.3). path is the prefix
// taken, for a message.
type propSet struct {
	path string
	keys map[string]ltext
}

// subset takes the keys under prefix and a dot out of p, as
// PropertiesUtil.extractSubset does.
func (p propSet) subset(prefix string) propSet {
	out := propSet{path: prefix, keys: map[string]ltext{}}
	if p.path != "" {
		out.path = p.path + "." + prefix
	}
	for k, v := range p.keys {
		if rest, ok := strings.CutPrefix(k, prefix+"."); ok {
			out.keys[rest] = v
			delete(p.keys, k)
		}
	}
	return out
}

// partition is p's dotted keys by their first part, in the order of their
// first line, as PropertiesUtil.partitionOnCommonPrefixes groups them; it
// drops an undotted key.
func (p propSet) partition() []propSet {
	var out []propSet
	for _, k := range p.sorted() {
		if id, _, ok := strings.Cut(k, "."); ok {
			if _, left := p.keys[k]; left {
				out = append(out, p.subset(id))
			}
		}
	}
	return out
}

// sorted is p's keys by line, then by name.
func (p propSet) sorted() []string {
	ks := make([]string, 0, len(p.keys))
	for k := range p.keys {
		ks = append(ks, k)
	}
	slices.SortFunc(ks, func(a, b string) int {
		if d := p.keys[a].line - p.keys[b].line; d != 0 {
			return d
		}
		return strings.Compare(a, b)
	})
	return ks
}

// line is the first line of p's keys.
func (p propSet) line() int {
	return p.keys[p.sorted()[0]].line
}

// need refuses p when it has no key attr or an empty one, as Log4j's
// Strings.isEmpty refuses it, and takes the key out.
func (p propSet) need(attr string) error {
	line := p.line()
	v, ok := p.keys[attr]
	delete(p.keys, attr)
	if !ok || v.raw == "" {
		return fmt.Errorf("line %d: %s has no %s, which Log4j refuses", line, p.path, attr)
	}
	return nil
}

// notEmpty refuses p when it sets attr to an empty value, which Log4j's
// Strings.isEmpty refuses as it refuses no value, and takes the key out.
// A missing attr is left to the reader, which names it.
func (p propSet) notEmpty(attr string) error {
	v, ok := p.keys[attr]
	delete(p.keys, attr)
	if ok && v.raw == "" {
		return fmt.Errorf("line %d: %s.%s is empty, which Log4j refuses", v.line, p.path, attr)
	}
	return nil
}

// checkLog4jKeys refuses a properties file that Log4j's
// PropertiesConfigurationBuilder fails on, or that builds a component the
// plugin does not read: a dotted key whose first part is none of the
// seven Log4j takes, case sensitive (any other builds a component named by
// it, and fails with no type, as Arbiter.s.type, Foo.s and
// rootlogger.level did in the second verify's probes); a script or a
// filter with no type, an appender's layout or a component below one with
// no type, an appender reference with no ref, a logger of a type Log4j does
// not know; and a custom level, monitorInterval or shutdownTimeout that
// Java does not parse as a number.
func checkLog4jKeys(keys []string, last map[string]ltext) error {
	all := propSet{keys: map[string]ltext{}}
	for _, k := range keys {
		all.keys[k] = last[k]
	}
	if err := checkLog4jNumbers(all); err != nil {
		return err
	}
	all.subset("property")
	steps := []func(propSet) error{checkLog4jScripts, checkLog4jLevels, checkLog4jFilters, checkLog4jAppenders, checkLog4jLoggers, checkLog4jRoot}
	for i, prefix := range []string{"script", "customLevel", "filter", "appender", "logger", "rootLogger"} {
		if err := steps[i](all.subset(prefix)); err != nil {
			return err
		}
	}
	for _, k := range all.sorted() {
		if strings.Contains(k, ".") {
			return fmt.Errorf("line %d: %s, a key Log4j does not know, which fails the configuration or builds a component the plugin does not read", all.keys[k].line, k)
		}
	}
	return nil
}

// checkLog4jNumbers refuses a monitorInterval that Integers.parseInt
// fails on, and a shutdownTimeout that Long.parseLong fails on.
func checkLog4jNumbers(p propSet) error {
	if v, ok := p.keys["monitorInterval"]; ok && !javaInt(v.raw, 32) {
		return fmt.Errorf("line %d: monitorInterval is %s, which Log4j does not read as a number", v.line, strconv.Quote(v.raw))
	}
	if v, ok := p.keys["shutdownTimeout"]; ok {
		if _, err := strconv.ParseInt(v.raw, 10, 64); err != nil {
			return fmt.Errorf("line %d: shutdownTimeout is %s, which Log4j does not read as a number", v.line, strconv.Quote(v.raw))
		}
	}
	return nil
}

// javaInt reports whether Log4j's Integers.parseInt reads s: empty, or a
// decimal of bits bits once String.trim has taken off what is at or below
// a space. Java reads digits of other scripts too, which the plugin
// refuses.
func javaInt(s string, bits int) bool {
	t := strings.TrimFunc(s, func(r rune) bool { return r <= ' ' })
	_, err := strconv.ParseInt(t, 10, bits)
	return s == "" || err == nil
}

// checkLog4jScripts refuses a script.<id> with no type.
func checkLog4jScripts(p propSet) error {
	for _, g := range p.partition() {
		if err := g.need("type"); err != nil {
			return err
		}
		if err := checkLog4jRest(g); err != nil {
			return err
		}
	}
	return nil
}

// checkLog4jLevels refuses a customLevel.<name> that is not a number.
func checkLog4jLevels(p propSet) error {
	for _, k := range p.sorted() {
		if v := p.keys[k]; !javaInt(v.raw, 32) {
			return fmt.Errorf("line %d: customLevel.%s is %s, which Log4j does not read as a number", v.line, k, strconv.Quote(v.raw))
		}
	}
	return nil
}

// checkLog4jFilters refuses a filter.<id> with no type, or a component
// below it with none.
func checkLog4jFilters(p propSet) error {
	for _, g := range p.partition() {
		if err := g.need("type"); err != nil {
			return err
		}
		if err := checkLog4jRest(g); err != nil {
			return err
		}
	}
	return nil
}

// checkLog4jAppenders refuses an appender's filter, layout, or other
// component with no type, and an empty name or type; an appender with no
// name or type at all is refused where the plugin reads it.
func checkLog4jAppenders(p propSet) error {
	for _, g := range p.partition() {
		for _, attr := range []string{"name", "type"} {
			if err := g.notEmpty(attr); err != nil {
				return err
			}
		}
		if err := checkLog4jFilters(g.subset("filter")); err != nil {
			return err
		}
		if l := g.subset("layout"); len(l.keys) > 0 {
			if err := l.need("type"); err != nil {
				return err
			}
			if err := checkLog4jRest(l); err != nil {
				return err
			}
		}
		if err := checkLog4jRest(g); err != nil {
			return err
		}
	}
	return nil
}

// checkLog4jLoggers refuses a logger.<id> with an empty name, of a type
// other than asyncLogger, or whose appender reference or filter is
// refused, and logger.root, which Log4j passes over whole. Log4j passes
// over a logger's other keys.
func checkLog4jLoggers(p propSet) error {
	for _, g := range p.partition() {
		if id := strings.TrimPrefix(g.path, "logger."); strings.TrimFunc(id, func(r rune) bool { return r <= ' ' }) == "root" {
			return fmt.Errorf("line %d: %s, which Log4j passes over, and the plugin does not read", g.line(), g.path)
		}
		if err := g.notEmpty("name"); err != nil {
			return err
		}
		if err := checkLog4jLogger(g, "asynclogger"); err != nil {
			return err
		}
	}
	return nil
}

// checkLog4jRoot is checkLog4jLoggers for rootLogger, whose one type is
// asyncRoot.
func checkLog4jRoot(p propSet) error {
	if len(p.keys) == 0 {
		return nil
	}
	return checkLog4jLogger(p, "asyncroot")
}

// checkLog4jLogger refuses a logger of a type other than async, which
// Log4j compares in any case; the plugin takes only ASCII letters so.
func checkLog4jLogger(g propSet, async string) error {
	if v, ok := g.keys["type"]; ok && asciiLower(v.raw) != async {
		return fmt.Errorf("line %d: %s.type is %s, which Log4j refuses for a logger", v.line, g.path, strconv.Quote(v.raw))
	}
	for _, r := range g.subset("appenderRef").partition() {
		if err := r.need("ref"); err != nil {
			return err
		}
		if err := checkLog4jFilters(r.subset("filter")); err != nil {
			return err
		}
	}
	return checkLog4jFilters(g.subset("filter"))
}

// asciiLower is s with its ASCII letters in lower case alone.
func asciiLower(s string) string {
	return strings.Map(func(r rune) rune {
		if 'A' <= r && r <= 'Z' {
			return r + 'a' - 'A'
		}
		return r
	}, s)
}

// checkLog4jRest refuses what processRemainingProperties fails on in a
// component's keys left over: each dotted key's first part names a
// component below it, which needs a type, and so on down.
func checkLog4jRest(p propSet) error {
	for _, k := range p.sorted() {
		id, _, ok := strings.Cut(k, ".")
		if _, left := p.keys[k]; !ok || !left || id == "" {
			continue
		}
		c := p.subset(id)
		if err := c.need("type"); err != nil {
			return err
		}
		if err := checkLog4jRest(c); err != nil {
			return err
		}
	}
	return nil
}
