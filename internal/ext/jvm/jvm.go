// Package jvm is the JVM application configuration plugin, errata-ext-jvm.
// It provides one kind, jvm, which reads the setting a JVM application's
// framework or logging library would use from the configuration files on
// its class path:
//
//   - spring: the value Spring Boot's Environment gives a property, from
//     application.properties and application.yml, their documents and
//     their profile files merged for a named set of profiles in Spring's
//     order, with ${placeholder:default} filled in from the files;
//   - logback: a logger's level, the appenders a logger writes to, and an
//     appender's file, from the logback-test.xml or logback.xml Logback
//     finds, with its ${var:-default} filled in from the file's own
//     properties;
//   - log4j2: the same, from the log4j2 configuration Log4j 2 finds, in
//     XML, YAML, JSON or properties, with its ${name:-default} filled in
//     from the configuration's Properties.
//
// The files a tool reads are those errata sends: each entry's description
// searches the class path directory the entry names (src/main/resources
// unless dir says otherwise) for every name the tool tries there, so the
// plugin finds the file the tool takes as the tool does (ADR 0030).
// Anything the request cannot show decides a value that is then not
// literal: an environment variable, a system property, a command line
// argument, a profile the entry does not name, a location spring.config.import
// names, or a file outside the class path directory, such as Spring's
// ./config/ in the working directory. The plugin evaluates nothing else
// and never runs a tool. Each tool's reading is held to a corpus of trees
// the tool itself read (oracle_test.go).
//
// It reads only the bytes a request carries. It opens no file, starts no
// program and uses no network: the depguard rule jvm-is-offline in
// .golangci.yml holds the package to a list of imports that do none of
// these, and a test of cmd/errata-ext-jvm holds every function the plugin
// links to the same.
package jvm

import (
	"io"

	"github.com/f-klement/errata/internal/plugin/serve"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// Name is the plugin's name, the key of its kind.
const Name = "jvm"

// Version is the plugin's release as describe writes it, without a v. The
// release sets it with -ldflags "-X <this package>.Version=0.1.0", from the
// tag errata-ext-jvm/v0.1.0 (ADR 0021); a build from source is a
// development build.
var Version = "0.0.0-dev"

// fields are the keys an entry of the kind takes besides errata's, in the
// order errata list prints them.
var fields = []wire.Field{
	{Name: "tool", Type: wire.TypeString, Required: true},
	{Name: "key", Type: wire.TypeString, Required: true},
	{Name: "select", Type: wire.TypeString},
	{Name: "profiles", Type: wire.TypeStrings},
	{Name: "dir", Type: wire.TypeString},
}

// Main answers the one request in stdin on stdout, as the plugin's main
// does, and returns the status to exit with (serve.Kind.Main).
func Main(stdin io.Reader, stdout, stderr io.Writer) int { return served().Main(stdin, stdout, stderr) }

// Respond reads one request and returns the reply to write
// (serve.Kind.Respond).
func Respond(request []byte) ([]byte, error) { return served().Respond(request) }

// served is the plugin as package serve answers for it, at Version. It
// speaks protocol 3 alone: protocol 1 sends only the files an entry lists,
// which cannot show that a profile's file is not there.
func served() serve.Kind[spec] {
	return serve.Kind[spec]{Name: Name, Version: Version, Speaks: []int{wire.Protocol3}, Where: wire.WhereFiles, Fields: fields,
		Parse: parseSpec, Written: spec.written, Description: describe, Extract: extract}
}

// describe is the description of an entry of spec s: its label, the
// search of the class path directory for the tool's files, and not literal,
// since a value may come from what errata does not see.
func describe(s spec) wire.Description {
	return wire.Description{Label: s.label(), NotLiteral: true, Searches: []wire.Search{s.search()}}
}

// extract replies to an extract request with the setting the tool would
// use, read from the files the request carries.
func extract(s spec, req wire.ExtractRequest) wire.ExtractReply {
	values, none, err := s.tool.read(s, req.Files)
	switch {
	case err != nil:
		return serve.Failed(err)
	case none != "":
		return serve.NoValue(none)
	}
	return wire.ExtractReply{Values: values}
}
