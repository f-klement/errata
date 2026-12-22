package gradlescan

import (
	"errors"
	"fmt"
	"strings"
	"testing"
)

// render is an expression as the tests write it: "s" a string, n a number,
// b a bool or null, t[...] a template, c[...] a chain, l[...] a list,
// m[...] a map, ? one the scan does not read.
func render(e *Expr) string {
	if e == nil {
		return "nil"
	}
	switch e.Kind {
	case Literal:
		if e.Lit == LitString {
			return fmt.Sprintf("%q", e.Value)
		}
		return e.Value
	case Template:
		var parts []string
		for _, p := range e.Parts {
			if p.Code != nil {
				parts = append(parts, "${"+render(p.Code)+"}")
			} else {
				parts = append(parts, fmt.Sprintf("%q", p.Text))
			}
		}
		return "t[" + strings.Join(parts, " ") + "]"
	case Chain:
		var steps []string
		for _, s := range e.Steps {
			switch s.Kind {
			case StepName:
				steps = append(steps, "."+s.Name)
			case StepCall:
				c := "(" + renderArgs(s.Args) + ")"
				if s.Closure {
					c += "{}"
				}
				steps = append(steps, c)
			case StepIndex:
				steps = append(steps, "["+renderArgs(s.Args)+"]")
			case StepValue:
				steps = append(steps, render(s.Value))
			}
		}
		return "c[" + strings.Join(steps, "") + "]"
	case List:
		var items []string
		for _, i := range e.Items {
			items = append(items, render(i))
		}
		return "l[" + strings.Join(items, " ") + "]"
	case Map:
		return "m[" + renderArgs(e.Args) + "]"
	default:
		return "?"
	}
}

func renderArgs(args []Arg) string {
	var out []string
	for _, a := range args {
		if a.Name != "" {
			out = append(out, a.Name+":"+render(a.Value))
		} else {
			out = append(out, render(a.Value))
		}
	}
	return strings.Join(out, " ")
}

// renderDecl is a declaration as the tests write it, with its line.
func renderDecl(d Decl) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%d ", d.Line)
	if d.Cond {
		b.WriteString("cond ")
	}
	path := strings.Join(d.Path, "/")
	switch d.Kind {
	case Assign:
		fmt.Fprintf(&b, "assign %s = %s", path, render(d.Value))
	case Call:
		kind := "call"
		if d.Command {
			kind = "command"
		}
		fmt.Fprintf(&b, "%s %s(%s)", kind, path, renderArgs(d.Args))
	case Dependency:
		fmt.Fprintf(&b, "dep %s %s %s", path, d.Conf, render(d.Value))
		if d.Rich != nil {
			fmt.Fprintf(&b, " rich(%s)", renderArgs(d.Rich))
		}
	case Plugin:
		fmt.Fprintf(&b, "plugin %s %s %s", path, d.Via, render(d.Value))
		if d.Version != nil {
			fmt.Fprintf(&b, " version %s", render(d.Version))
		}
		if d.Apply != nil {
			fmt.Fprintf(&b, " apply %s", render(d.Apply))
		}
	case Local:
		fmt.Fprintf(&b, "local %s = %s", path, render(d.Value))
	case ByProject:
		fmt.Fprintf(&b, "byproject %s", path)
	case Block:
		fmt.Fprintf(&b, "block %s", path)
	}
	return b.String()
}

// scan is the rendered declarations of src in dsl, or the error.
func scan(t *testing.T, dsl DSL, src string) []string {
	t.Helper()
	var out []string
	err := Scan([]byte(src), dsl, nil, func(d Decl) error {
		out = append(out, renderDecl(d))
		return nil
	})
	if err != nil {
		out = append(out, "error "+err.Error())
	}
	return out
}

func check(t *testing.T, dsl DSL, src string, want ...string) {
	t.Helper()
	got := scan(t, dsl, src)
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("scan of\n%s\ngot\n  %s\nwant\n  %s", src, strings.Join(got, "\n  "), strings.Join(want, "\n  "))
	}
}

func TestGroovyAssignmentsAndCommands(t *testing.T) {
	check(t, Groovy, "version = '1.2.3'\ngroup = \"com.example\"\n",
		`1 assign version = "1.2.3"`, `2 assign group = "com.example"`)
	check(t, Groovy, "android {\n  defaultConfig {\n    minSdkVersion 24\n    versionName \"1.0\"\n  }\n}\n",
		`1 block android`, `2 block android/defaultConfig`,
		`3 command android/defaultConfig/minSdkVersion(24)`,
		`4 command android/defaultConfig/versionName("1.0")`)
	check(t, Groovy, "sourceCompatibility = JavaVersion.VERSION_17\n",
		`1 assign sourceCompatibility = c[.JavaVersion.VERSION_17]`)
	check(t, Groovy, "version = '1.' +\n  '2'\nx = 3\n",
		`1 assign version = ?`, `3 assign x = 3`)
	check(t, Groovy, "version = rootProject.version\n",
		`1 assign version = c[.rootProject.version]`)
	check(t, Groovy, "project.version = \"${major}.${minor}\"\n",
		`1 assign version = t[${c[.major]} "." ${c[.minor]}]`)
	check(t, Groovy, "version = \"$major.${libs.versions.x.get()}\"\n",
		`1 assign version = t[${c[.major]} "." ${c[.libs.versions.x.get()]}]`)
	check(t, Groovy, "version '1.0'\n", `1 command version("1.0")`)
	check(t, Groovy, "apply plugin: 'java'\n", `1 command apply(plugin:"java")`)
	check(t, Groovy, "x = 0x10\ny = 1_000\nz = true\nw = null\n",
		`1 assign x = ?`, `2 assign y = ?`, `3 assign z = true`, `4 assign w = null`)
	check(t, Groovy, "version += '-SNAPSHOT'\n", `1 assign version = ?`)
	// A line that starts with an operator Groovy 4 allows a line end
	// before goes on the expression of the line before (GroovyParser.g4,
	// nls before the operator).
	for _, op := range []string{"? 'b' : 'c'", "?: 'b'", "== 'a'", "!= 'a'", "* 2", "% 2", "<< 'b'", "< 'b'",
		"<=> 'b'", "=~ 'b'", "& 1", "| 1", "^ 1", "&& b", "|| b", "in ['a']", "!in ['a']",
		"instanceof String", "!instanceof String", "as int", "..< 'b'", ".& x", ":: x"} {
		check(t, Groovy, "version = 'a'\n  "+op+"\ngroup = 'g'\n",
			`1 assign version = ?`, `3 assign group = "g"`)
	}
	check(t, Groovy, "version = isRelease\n  ? '1.0'\n  : '1.0-SNAPSHOT'\n", `1 assign version = ?`)
	check(t, Groovy, "version = 'a'\n  + 'b'\n", `1 assign version = "a"`)
	check(t, Groovy, "version = 'a'\n!b\n", `1 assign version = "a"`)
	check(t, Groovy, "version = 'a'\n! in b\n", `1 assign version = "a"`)
	// A cast to String keeps the value; any other cast does not.
	check(t, Groovy, "version = '1' as String\ngroup = property('g')\n  as String\nx = 1 as String\ny = 'a' as Integer\n",
		`1 assign version = "1"`, `2 assign group = c[.property("g")]`, `4 assign x = 1`, `5 assign y = ?`)
}

// The planted break: set() in an ext { } block read as a call.
func TestGroovyExt(t *testing.T) {
	check(t, Groovy, "ext.kotlinVersion = '2.2.0'\n", `1 assign ext/kotlinVersion = "2.2.0"`)
	check(t, Groovy, "ext {\n  a = '1'\n  set('b', '2')\n}\n",
		`1 block ext`, `2 assign ext/a = "1"`, `3 assign ext/b = "2"`)
	check(t, Groovy, "ext['c'] = '3'\next.set('d', '4')\nproject.ext.e = '5'\n",
		`1 assign ext/c = "3"`, `2 assign ext/d = "4"`, `3 assign ext/e = "5"`)
	check(t, Groovy, "rootProject.ext.f = '6'\n", `1 assign rootProject/ext/f = "6"`)
	// buildscript { } sets the project's ext properties.
	check(t, Groovy, "buildscript {\n  ext.a = '1'\n  ext { b = '2'; set('c', '3') }\n  ext.set('d', '4')\n  project.ext['e'] = '5'\n  repositories { ext.f = '6' }\n}\n",
		`1 block buildscript`, `2 assign ext/a = "1"`, `3 block ext`, `3 assign ext/b = "2"`, `3 assign ext/c = "3"`,
		`4 assign ext/d = "4"`, `5 assign ext/e = "5"`, `6 block buildscript/repositories`, `6 assign buildscript/repositories/ext/f = "6"`)
	check(t, Kotlin, "buildscript {\n  extra[\"a\"] = \"1\"\n  val b by extra(\"2\")\n}\n",
		`1 block buildscript`, `2 assign ext/a = "1"`, `3 assign ext/b = "2"`, `3 local buildscript/b = c[.ext.b]`)
}

// The planted breaks: the body of an if, and a block Gradle runs later,
// read as running once.
func TestGroovyLocalsAndControl(t *testing.T) {
	check(t, Groovy, "def v = '1'\nString w = '2'\ndef f(x) { x }\n",
		`1 local v = "1"`, `2 local w = "2"`)
	check(t, Groovy, "if (ci) {\n  version = '1'\n} else {\n  version = '2'\n}\n",
		`2 cond assign version = "1"`, `4 cond assign version = "2"`)
	check(t, Groovy, "afterEvaluate {\n  version = '1'\n}\n",
		`1 cond block afterEvaluate`, `2 cond assign afterEvaluate/version = "1"`)
	check(t, Groovy, "import org.x.Y\nversion = '1'\n", `2 assign version = "1"`)
	check(t, Groovy, "tasks.named('test') {\n  maxParallelForks 2\n}\n",
		`1 cond block tasks/named/test`, `2 cond command tasks/named/test/maxParallelForks(2)`)
}

// The planted break: a dependency's closure read as a block of the
// script, so its version { } block is lost.
func TestGroovyDependencies(t *testing.T) {
	check(t, Groovy, "dependencies {\n  implementation 'g:a:1'\n  testImplementation group: 'g', name: 'b', version: '2'\n}\n",
		`1 block dependencies`,
		`2 dep dependencies implementation "g:a:1"`,
		`3 dep dependencies testImplementation m[group:"g" name:"b" version:"2"]`)
	check(t, Groovy, "dependencies {\n  implementation platform('g:bom:1')\n  api libs.guava\n  implementation('g:c:1') {\n    version { strictly '1.0' }\n  }\n}\n",
		`1 block dependencies`,
		`2 dep dependencies implementation c[.platform("g:bom:1")]`,
		`3 dep dependencies api c[.libs.guava]`,
		`4 dep dependencies implementation "g:c:1" rich(strictly:"1.0")`)
	check(t, Groovy, "dependencies {\n  implementation 'g:a:1', 'g:b:2'\n}\n",
		`1 block dependencies`, `2 dep dependencies implementation "g:a:1"`, `2 dep dependencies implementation "g:b:2"`)
	check(t, Groovy, "dependencies {\n  constraints {\n    implementation 'g:a:1'\n  }\n}\n",
		`1 block dependencies`, `2 block dependencies/constraints`,
		`3 dep dependencies/constraints implementation "g:a:1"`)
	check(t, Groovy, "dependencies {\n  implementation \"g:a:$v\"\n}\n",
		`1 block dependencies`, `2 dep dependencies implementation t["g:a:" ${c[.v]}]`)
}

func TestGroovyPlugins(t *testing.T) {
	check(t, Groovy, "plugins {\n  id 'java'\n  id 'org.x' version '1.0' apply false\n  alias(libs.plugins.y)\n}\n",
		`1 block plugins`,
		`2 plugin plugins id "java"`,
		`3 plugin plugins id "org.x" version "1.0" apply false`,
		`4 plugin plugins alias c[.libs.plugins.y]`)
	check(t, Groovy, "pluginManagement {\n  plugins {\n    id 'a' version \"$v\"\n  }\n}\n",
		`1 block pluginManagement`, `2 block pluginManagement/plugins`,
		`3 plugin pluginManagement/plugins id "a" version t[${c[.v]}]`)
}

// The planted break: a run of $ longer than a string's prefix read as
// text.
func TestKotlin(t *testing.T) {
	check(t, Kotlin, "version = \"1.2.3\"\ngroup = \"g\"\n",
		`1 assign version = "1.2.3"`, `2 assign group = "g"`)
	check(t, Kotlin, "plugins {\n  `java-library`\n  kotlin(\"jvm\") version \"2.2.0\"\n  id(\"x\") version libs.versions.x.get() apply false\n  alias(libs.plugins.y)\n}\n",
		`1 block plugins`,
		`2 plugin plugins accessor "java-library"`,
		`3 plugin plugins kotlin "jvm" version "2.2.0"`,
		`4 plugin plugins id "x" version c[.libs.versions.x.get()] apply false`,
		`5 plugin plugins alias c[.libs.plugins.y]`)
	check(t, Kotlin, "dependencies {\n  implementation(\"g:a:1\")\n  \"kapt\"(\"g:b:2\")\n  testImplementation(group = \"g\", name = \"c\", version = \"3\")\n  implementation(libs.guava)\n}\n",
		`1 block dependencies`,
		`2 dep dependencies implementation "g:a:1"`,
		`3 dep dependencies kapt "g:b:2"`,
		`4 dep dependencies testImplementation m[group:"g" name:"c" version:"3"]`,
		`5 dep dependencies implementation c[.libs.guava]`)
	check(t, Kotlin, "val a: String by project\nval b by extra(\"1\")\nextra[\"c\"] = \"2\"\nextra.set(\"d\", \"3\")\nval e = \"4\"\n",
		`1 byproject a`,
		`2 assign ext/b = "1"`, `2 local b = c[.ext.b]`,
		`3 assign ext/c = "2"`, `4 assign ext/d = "3"`, `5 local e = "4"`)
	check(t, Kotlin, "version = \"${project.property(\"major\")}.1\"\n",
		`1 assign version = t[${c[.project.property("major")]} ".1"]`)
	check(t, Kotlin, "java.sourceCompatibility = JavaVersion.VERSION_17\nkotlin.jvmToolchain(17)\n",
		`1 assign java/sourceCompatibility = c[.JavaVersion.VERSION_17]`, `2 call kotlin/jvmToolchain(17)`)
	check(t, Kotlin, "android {\n  compileSdk = 35\n  namespace = \"x\"\n}\n",
		`1 block android`, `2 assign android/compileSdk = 35`, `3 assign android/namespace = "x"`)
	check(t, Kotlin, "val v = \"$$x\"\n", `1 local v = t["$" ${c[.x]}]`)
	check(t, Kotlin, "version = $$\"$x$$y\"\n", `1 assign version = t["$x" ${c[.y]}]`)
	check(t, Kotlin, "version = \"\\u0041\\t\"\n", `1 assign version = "A\t"`)
	// A line that starts with . ?. : as as? ?: && || goes on the line
	// before (KotlinExpressionParsing.java, ALLOW_NEWLINE_OPERATIONS); any
	// other operator, Groovy's among them, starts a statement.
	for _, op := range []string{"?: \"b\"", "&& b", "|| b", "as Int", "as? String", ": Int"} {
		check(t, Kotlin, "version = \"a\"\n  "+op+"\ngroup = \"g\"\n",
			`1 assign version = ?`, `3 assign group = "g"`)
	}
	check(t, Kotlin, "version = \"a\"\n  == \"b\"\n", `1 assign version = "a"`)
	check(t, Kotlin, "version = \"a\"\n  *.b\n", `1 assign version = "a"`)
	// A cast to String keeps the value. A cast to String? does not compile
	// when set on a property that is not nullable, a cast of a number, a
	// bool or null fails in Kotlin, and any other cast is not read.
	check(t, Kotlin, "version = property(\"v\") as String\ngroup = findProperty(\"g\") as String?\nval a = \"x\"\n  as String\nval b = 1 as String\nval c = \"x\" as Any\nval d = \"x\" as? String\n",
		`1 assign version = c[.property("v")]`, `2 assign group = ?`, `3 local a = "x"`,
		`5 local b = ?`, `6 local c = ?`, `7 local d = ?`)
}

// The planted break: a block the file ends in left unrefused.
func TestRefusals(t *testing.T) {
	check(t, Groovy, "android {\n", `1 block android`, `error line 1: a { is not closed: errata looked for its } to the end of the file`)
	check(t, Kotlin, "}\n", `error line 1: a } closes no {`)
	check(t, Groovy, strings.Repeat("a {", MaxDepth+1)+strings.Repeat("}", MaxDepth+1),
		func() []string {
			var out []string
			for i := 1; i <= MaxDepth; i++ {
				out = append(out, "1 block "+strings.TrimSuffix(strings.Repeat("a/", i), "/"))
			}
			return append(out, fmt.Sprintf("error line 1: nested more than %d levels deep, the limit", MaxDepth))
		}()...)
	stop := errors.New("stop")
	if err := Scan([]byte("a = 1\nb = 2\n"), Groovy, nil, func(Decl) error { return stop }); !errors.Is(err, stop) {
		t.Errorf("Scan returned %v, want visit's error", err)
	}
	if err := Scan(nil, 0, nil, nil); err == nil {
		t.Error("Scan of no DSL returned no error")
	}
}

func TestDSLOf(t *testing.T) {
	for file, want := range map[string]DSL{"build.gradle": Groovy, "a/settings.gradle.kts": Kotlin, "x.kts": 0, "gradle.properties": 0} {
		if got := DSLOf(file); got != want {
			t.Errorf("DSLOf(%q) = %d, want %d", file, got, want)
		}
	}
}

// The planted breaks: a provider's .get() kept as a step of the chain,
// a provider read as its value, and libs.findVersion("x"), which Gradle
// has no method for, read as a catalog reference.
func TestRefOf(t *testing.T) {
	for _, c := range []struct {
		dsl  DSL
		expr string
		want string
	}{
		{Groovy, "libs.versions.guava", "1 versions.guava provider"},
		{Kotlin, "libs.versions.guava.get()", "1 versions.guava"},
		{Kotlin, "libs.versions.kotlin.asProvider().get()", "1 versions.kotlin"},
		{Kotlin, "libs.versions.kotlin.asProvider()", "1 versions.kotlin provider"},
		{Groovy, "libs.findVersion('x').get()", "none"},
		{Groovy, "libs.findVersion('x')", "none"},
		{Groovy, "libs.findLibrary('a').get()", "none"},
		{Groovy, "libs.androidx.core", "1 androidx.core provider"},
		{Groovy, "property('x')", "2 x"},
		{Kotlin, "findProperty(\"x\")", "2 x"},
		{Kotlin, "project.property(\"x\")", "2 x"},
		{Kotlin, "providers.gradleProperty(\"x\").get()", "6 x"},
		{Kotlin, "providers.gradleProperty(\"x\").orNull", "6 x"},
		{Kotlin, "providers.gradleProperty(\"x\").getOrNull()", "6 x"},
		{Kotlin, "providers.gradleProperty(\"x\")", "6 x provider"},
		{Groovy, "providers.gradleProperty('x').get()", "6 x"},
		{Groovy, "providers.gradleProperty('x')", "6 x provider"},
		{Groovy, "providers.gradleProperty('x').orNull", "6 x"},
		{Groovy, "providers.gradleProperty('x').getOrNull()", "6 x"},
		{Groovy, "ext.x.get()", "3 x"},
		{Groovy, "ext.x", "3 x"},
		{Groovy, "project.ext['x']", "3 x"},
		{Kotlin, "extra[\"x\"]", "3 x"},
		{Kotlin, "project.extra.get(\"x\")", "3 x"},
		{Groovy, "rootProject.ext.x", "3 x root"},
		{Groovy, "project.x", "4 x"},
		{Groovy, "x", "5 x"},
		{Groovy, "'x'", "none"},
		{Groovy, "property(name)", "none"},
		{Groovy, "a.b", "none"},
		{Groovy, "libs.findVersion(v)", "none"},
		{Groovy, "providers.environmentVariable('x')", "none"},
		{Groovy, "rootProject.version", "none"},
	} {
		var got string
		err := Scan([]byte("v = "+c.expr+"\n"), c.dsl, nil, func(d Decl) error {
			r, ok := RefOf(d.Value)
			got = "none"
			if ok {
				got = fmt.Sprintf("%d %s", r.Kind, r.Name)
				if r.Root {
					got += " root"
				}
				if r.Provider {
					got += " provider"
				}
			}
			return nil
		})
		if err != nil || got != c.want {
			t.Errorf("RefOf(%s) = %q, %v; want %q", c.expr, got, err, c.want)
		}
	}
	if _, ok := RefOf(nil); ok {
		t.Error("RefOf(nil) is a reference")
	}
}

// The shapes of statement the scan reads past or around: types, generics,
// annotations, modifiers, control flow and the forms of list and map.
// The planted breaks: a Kotlin type's > not counted, and a modifier before
// a Groovy local read as an assignment.
func TestShapes(t *testing.T) {
	check(t, Kotlin, "val m: Map<String, List<*>>? = null\nval n: a.B? = \"x\"\nprivate val o = 1\n@Suppress(\"x\") val p = 2\n",
		`1 local m = null`, `2 local n = "x"`, `3 local o = 1`, `4 local p = 2`)
	check(t, Kotlin, "val (a, b) = pair\nval c by lazy { 1 }\nval d = 1 + 2\nwhen (x) {\n  1 -> version = \"9\"\n}\nfun f() { version = \"8\" }\n",
		`2 local c = ?`, `3 local d = ?`)
	check(t, Groovy, "x = [:]\ny = [1, 'a']\nz = [a: 1, 'b': 2]\nw = [a: 1, 2]\nv = [1, a: 2]\n",
		`1 assign x = m[]`, `2 assign y = l[1 "a"]`, `3 assign z = m[a:1 b:2]`, `4 assign w = ?`, `5 assign v = ?`)
	check(t, Groovy, "if (a) version = '1'\nelse if (b) version = '2'\nelse { version = '3' }\nswitch (x) { case 1: version = '4' }\nwhile (c) { x++ }\nfor (i in l) x -= 1\n",
		`1 cond assign version = "1"`, `2 cond assign version = "2"`, `3 cond assign version = "3"`,
		`5 cond assign x = ?`, `6 cond assign x = ?`)
	check(t, Groovy, "def String v = 'a'\nint n = 2\nString s\ndef m(x) { version = '1' }\nstatic final w = 'b'\n",
		`1 local v = "a"`, `2 local n = 2`, `3 local s = nil`, `5 local w = "b"`)
	check(t, Groovy, "android.buildTypes.getByName('release') {\n  minifyEnabled true\n}\nconfigurations.all { x = 1 }\nfoo(bar) { y = 2 }\n",
		`1 block android/buildTypes/getByName/release`, `2 command android/buildTypes/getByName/release/minifyEnabled(true)`,
		`4 cond block configurations/all`, `4 cond assign configurations/all/x = 1`, `5 cond assign foo(bar)/y = 2`)
	check(t, Groovy, "x = (1)\ny = (1\nz = 'a'.trim()\nw = a?.b*.c\n",
		`1 assign x = 1`, `2 assign y = ?`, `3 assign z = c["a".trim()]`, `4 assign w = c[.a.b.c]`)
	check(t, Groovy, "a.b = 1\nproject.ext['k'] = 2\n'x'.y = 3\nf().z = 4\next.set(k, 5)\nfoo.set(6)\nset('a', 1)\n",
		`1 assign a/b = 1`, `2 assign ext/k = 2`, `6 assign foo = 6`, `7 call set("a" 1)`)
	check(t, Kotlin, "tasks.register<Copy>(\"c\") { version = \"1\" }\nx = a ?: b\ny = a\n  ?.b\n",
		`2 assign x = ?`, `3 assign y = c[.a.b]`)
	check(t, Groovy, "dependencies {\n  constraints { add('api', 'g:a:1') }\n  components { all { x = 1 } }\n  implementation(project(':a')) { transitive = false }\n  modules 'x'\n}\n",
		`1 block dependencies`, `2 block dependencies/constraints`, `2 dep dependencies/constraints api "g:a:1"`,
		`3 block dependencies/components`, `3 cond block dependencies/components/all`, `3 cond assign dependencies/components/all/x = 1`,
		`4 cond assign dependencies/implementation/transitive = false`,
		`4 dep dependencies implementation c[.project(":a")]`, `5 command dependencies/modules("x")`)
	check(t, Groovy, "plugins {\n  id('a').version('1')\n  id 'b' foo 'c'\n  apply plugin: 'x'\n}\n",
		`1 block plugins`, `2 plugin plugins id "a" version "1"`, `4 command plugins/apply(plugin:"x")`)
	check(t, Kotlin, "plugins {\n  id(\"a\") version \"1\" apply false\n  id(\"b\") foo \"c\"\n}\n",
		`1 block plugins`, `2 plugin plugins id "a" version "1" apply false`)
}

// A scan that takes more steps than its watchdog allows stops, refused at
// the line it had reached, and the watchdog's limit grows with the file.
// The planted breaks: the watchdog that never stops, and its stop put at
// line 1.
func TestWatchdogStopsTheScan(t *testing.T) {
	src := []byte("a = 1\nb = 2\nc = 3\nd = 4\n")
	for limit, want := range map[int]int{3: 1, 15: 2, 25: 3} {
		err := scanUnder(src, Groovy, nil, nil, &watchdog{limit: limit})
		var e *Error
		if !errors.As(err, &e) || e.Line != want || !strings.Contains(e.Msg, "errata stopped the scan here") {
			t.Errorf("scan past a watchdog of %d steps returned %v, want a stop at line %d", limit, err, want)
		}
	}
	if w := newWatchdog(10); w.limit != stepsPerByte*10+minSteps {
		t.Errorf("the limit of 10 bytes is %d", w.limit)
	}
	defer func() {
		if r := recover(); r != "other" {
			t.Errorf("a panic not the watchdog's was recovered: %v", r)
		}
	}()
	var other error
	func() {
		defer stopped(&other)
		panic("other")
	}()
}
