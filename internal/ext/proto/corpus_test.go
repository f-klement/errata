package proto

import (
	"cmp"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"google.golang.org/protobuf/encoding/prototext"
	"google.golang.org/protobuf/types/descriptorpb"

	"github.com/f-klement/errata/internal/plugin/accepttest"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// The corpus in testdata/corpus, a proto2, a proto3 and an edition 2023
// file, reads as a compiler of Protocol Buffers reads it, and so do the
// four files of testdata/protoc, protoc's own descriptor.proto and its
// three edition features files, which set the repeated options targets
// and edition_defaults more than once. descriptors.txtpb in each directory
// is the compiler's descriptor set of its files, with its source info,
// written in protobuf's text format, since the repository tracks no
// binary.
//
// bufbuild/protocompile v0.14.1 wrote the corpus's set, which builds the
// descriptors protoc builds, through protodesc.ToFileDescriptorProto, with
// SourceInfoStandard and WithStandardImports. protoc 33.1 wrote the set of
// testdata/protoc, from the include directory of its release, as
//
//	protoc --include_source_info --descriptor_set_out=/dev/stdout \
//	    google/protobuf/descriptor.proto google/protobuf/cpp_features.proto \
//	    google/protobuf/go_features.proto google/protobuf/java_features.proto |
//	  protoc --decode=google.protobuf.FileDescriptorSet \
//	    google/protobuf/descriptor.proto |
//	  grep -vE '^ *(leading_comments|trailing_comments|leading_detached_comments):'
//
// the grep dropping the comments, which the test does not read. protoc
// writes an edition's location at the path of syntax, 12, where
// protocompile writes 14.
//
// For each file the test asks the plugin for the package, the syntax or
// edition, each field's number, each enum value's number, each method's
// name, what each message and enum reserves, and each default of an
// integer, a bool or a string, and wants the descriptor's value at the
// descriptor's line: the files end their lines with LF alone, where the
// compiler's lines and errata's are one. A float's default errata returns
// as written, and the compiler as it prints the number, so those are not
// compared. Each file is read once, and each path walked over what the
// read gives, as the plugin walks it. Planted break: once refusing a
// repeated option.
func TestTheCorpusReadsAsTheCompilerReadsIt(t *testing.T) {
	for dir, files := range map[string]int{"corpus": 3, "protoc": 4} {
		t.Run(dir, func(t *testing.T) { readsAsTheCompiler(t, filepath.Join("testdata", dir), files) })
	}
}

// readsAsTheCompiler compares each of the files in dir with the
// descriptor set there, which must hold files of them.
func readsAsTheCompiler(t *testing.T, dir string, files int) {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(dir, "descriptors.txtpb"))
	if err != nil {
		t.Fatal(err)
	}
	var set descriptorpb.FileDescriptorSet
	if err := prototext.Unmarshal(data, &set); err != nil {
		t.Fatal(err)
	}
	if len(set.File) != files {
		t.Fatalf("the descriptor set holds %d files, want %d", len(set.File), files)
	}
	for _, fd := range set.File {
		src, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(fd.GetName())))
		if err != nil {
			t.Fatal(err)
		}
		f := accepttest.File(fd.GetName(), string(src))
		model, sc, err := parse(f, 32<<20)
		if err != nil {
			t.Fatalf("errata reads nothing of %s: %v", fd.GetName(), err)
		}
		c := &corpus{t: t, fd: fd, f: f, model: model, src: sc, lines: map[string]int{}, text: string(src)}
		for _, l := range fd.GetSourceCodeInfo().GetLocation() {
			c.lines[key(l.GetPath())] = int(l.GetSpan()[0]) + 1
		}
		c.file()
	}
}

// corpus compares one file of the corpus with the compiler's descriptor of it.
type corpus struct {
	t     *testing.T
	fd    *descriptorpb.FileDescriptorProto
	f     wire.File
	model *declared
	src   *src
	lines map[string]int // the first line of each element, by its source info path
	text  string         // the file as the corpus writes it
}

// key writes a source info path as a map key.
func key(path []int32) string {
	parts := make([]string, len(path))
	for i, p := range path {
		parts[i] = strconv.Itoa(int(p))
	}
	return strings.Join(parts, ",")
}

// want is the value an extract shows at the line of the element at path.
func (c *corpus) want(path []int32, text, k string) string {
	line, ok := c.lines[key(path)]
	if !ok && len(path) > 1 && path[len(path)-2] == 10 {
		// protocompile v0.14.1 writes no span for an edition's reserved
		// names, which are names and not strings; the line is that of
		// the reserved statement in the corpus that names text.
		line, ok = c.reservedLine(text)
	}
	if !ok {
		c.t.Fatalf("%s: the compiler wrote no location for %v", c.fd.GetName(), path)
	}
	return c.fd.GetName() + ":" + strconv.Itoa(line) + "=" + text + " key " + k
}

// reservedLine is the line of the corpus's reserved statement that names
// name without quotes.
func (c *corpus) reservedLine(name string) (int, bool) {
	for i, l := range strings.Split(c.text, "\n") {
		fields := strings.FieldsFunc(l, func(r rune) bool { return r == ' ' || r == ',' || r == ';' })
		if len(fields) > 1 && fields[0] == "reserved" && slices.Contains(fields[1:], name) {
			return i + 1, true
		}
	}
	return 0, false
}

// same compares the plugin's values of path with want, or with no value
// when want is empty.
func (c *corpus) same(path string, want ...string) {
	c.t.Helper()
	if len(want) == 0 {
		want = []string{"no value: nothing in " + c.fd.GetName() + " matches the path " + path}
	}
	steps, err := parsePath(path)
	sp := spec{steps: steps}
	if err != nil {
		c.t.Fatalf("%s: %v", path, err)
	}
	w := &walk{s: sp, src: c.src, room: wire.MaxValues, values: []wire.Value{}}
	w.top(c.model)
	if w.err != nil {
		c.t.Errorf("%s %s: the walk ends on an error: %v", c.fd.GetName(), path, w.err)
		return
	}
	reply := wire.ExtractReply{Values: w.values}
	if len(w.values) == 0 {
		msg := sp.nothing([]wire.File{c.f})
		reply = wire.ExtractReply{NoValue: &msg}
	}
	got := shown(reply)
	if !slices.Equal(got, want) {
		c.t.Errorf("%s %s: got\n  %s\nwant, as the compiler reads it,\n  %s", c.fd.GetName(), path, strings.Join(got, "\n  "), strings.Join(want, "\n  "))
	}
}

// file compares the file's package, syntax or edition, and each of its
// messages, enums and services.
func (c *corpus) file() {
	c.same("package", c.want([]int32{2}, c.fd.GetPackage(), "package"))
	if c.fd.GetSyntax() == "editions" {
		at := []int32{14}
		if _, ok := c.lines["14"]; !ok {
			at = []int32{12}
		}
		c.same("edition", c.want(at, strings.TrimPrefix(c.fd.GetEdition().String(), "EDITION_"), "edition"))
	} else {
		// A descriptor leaves proto2's syntax empty, as protoc does.
		c.same("syntax", c.want([]int32{12}, cmp.Or(c.fd.GetSyntax(), "proto2"), "syntax"))
	}
	for i, m := range c.fd.GetMessageType() {
		c.message("message."+m.GetName(), m, []int32{4, int32(i)})
	}
	for i, e := range c.fd.GetEnumType() {
		c.enum("enum."+e.GetName(), e, []int32{5, int32(i)})
	}
	for i, s := range c.fd.GetService() {
		for j, m := range s.GetMethod() {
			c.same("service."+s.GetName()+".rpc."+m.GetName(), c.want([]int32{6, int32(i), 2, int32(j), 1}, m.GetName(), m.GetName()))
		}
	}
}

// message compares m's fields, defaults and reservations, and the
// messages and enums in it, which the compiler keeps for a map's entries too.
func (c *corpus) message(at string, m *descriptorpb.DescriptorProto, path []int32) {
	if m.GetOptions().GetMapEntry() {
		return
	}
	for j, f := range m.GetField() {
		fp := append(slices.Clone(path), 2, int32(j))
		c.same(at+".field."+f.GetName(), c.want(append(slices.Clone(fp), 3), strconv.Itoa(int(f.GetNumber())), f.GetName()))
		c.fieldDefault(at+".field."+f.GetName()+".option.default", f, fp)
	}
	var numbers, names []string
	for k, r := range m.GetReservedRange() {
		numbers = append(numbers, c.want(append(slices.Clone(path), 9, int32(k)), rangeText(r.GetStart(), r.GetEnd()-1, maxField), "reserved"))
	}
	for k, n := range m.GetReservedName() {
		names = append(names, c.want(append(slices.Clone(path), 10, int32(k)), n, "reserved"))
	}
	c.same(at+".reserved.number", numbers...)
	c.same(at+".reserved.name", names...)
	for k, n := range m.GetNestedType() {
		c.message(at+".message."+n.GetName(), n, append(slices.Clone(path), 3, int32(k)))
	}
	for k, e := range m.GetEnumType() {
		c.enum(at+".enum."+e.GetName(), e, append(slices.Clone(path), 4, int32(k)))
	}
}

// fieldDefault compares the default of f, at fp, when it is an integer, a
// bool or a string, which errata and the compiler write alike.
func (c *corpus) fieldDefault(at string, f *descriptorpb.FieldDescriptorProto, fp []int32) {
	if slices.Contains([]descriptorpb.FieldDescriptorProto_Type{
		descriptorpb.FieldDescriptorProto_TYPE_FLOAT, descriptorpb.FieldDescriptorProto_TYPE_DOUBLE,
		descriptorpb.FieldDescriptorProto_TYPE_BYTES, descriptorpb.FieldDescriptorProto_TYPE_ENUM,
	}, f.GetType()) {
		return
	}
	if f.DefaultValue == nil {
		c.same(at)
		return
	}
	c.same(at, c.want(append(slices.Clone(fp), 7), f.GetDefaultValue(), "default"))
}

// enum compares e's values and reservations.
func (c *corpus) enum(at string, e *descriptorpb.EnumDescriptorProto, path []int32) {
	for j, v := range e.GetValue() {
		c.same(at+".value."+v.GetName(), c.want(append(slices.Clone(path), 2, int32(j), 2), strconv.Itoa(int(v.GetNumber())), v.GetName()))
	}
	var numbers, names []string
	for k, r := range e.GetReservedRange() {
		numbers = append(numbers, c.want(append(slices.Clone(path), 4, int32(k)), rangeText(r.GetStart(), r.GetEnd(), maxEnum), "reserved"))
	}
	for k, n := range e.GetReservedName() {
		names = append(names, c.want(append(slices.Clone(path), 5, int32(k)), n, "reserved"))
	}
	c.same(at+".reserved.number", numbers...)
	c.same(at+".reserved.name", names...)
}

// rangeText writes from to to as errata writes a reserved range, to max
// when it reaches hi.
func rangeText(from, to int32, hi int64) string {
	switch {
	case int64(to) == hi:
		return strconv.Itoa(int(from)) + " to max"
	case to == from:
		return strconv.Itoa(int(from))
	}
	return strconv.Itoa(int(from)) + " to " + strconv.Itoa(int(to))
}
