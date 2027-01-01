// Package aspnetcore is the ASP.NET Core extractor plugin,
// errata-ext-aspnetcore. It provides one kind, aspnetcore, which reads the
// configuration WebApplication.CreateBuilder builds from a content root's
// appsettings files, without running .NET, and the launch profiles of a
// launchSettings.json. It speaks plugin protocol 3
// (docs/plugin-protocol.md) through package serve, one request a run, and
// its searches have errata send the files beside the entry's
// appsettings.json that the application reads.
//
// The configuration is the layers ASP.NET Core 10.0 builds, lowest first:
// the variables a launch profile sets that start with ASPNETCORE_, then
// those that start with DOTNET_, each without its prefix;
// appsettings.json; appsettings.<environment>.json; and every variable the
// profile sets, by its whole name. A key is its names joined by :, read in
// any case as StringComparer.OrdinalIgnoreCase reads it, and an array's
// items are the keys 0, 1 and on below it, so a later layer replaces a
// scalar and an item by its index, and merges an object key by key. A
// variable's __ is a :. The environment is the one the entry names,
// Production when it names none, or the one the profile's
// ASPNETCORE_ENVIRONMENT or DOTNET_ENVIRONMENT names, the latter first.
//
// What errata cannot see is in each value's condition: the environment the
// application starts in and its command line may set any key over the
// files, and in the environment Development user secrets may too, which
// live outside the repository. A value dotnet run fills in from that
// environment, a %NAME% in a profile's variable, is not literal, and so is
// every value of a profile that passes commandLineArgs.
//
// Each rule follows Microsoft.Extensions.Configuration.Json,
// Microsoft.Extensions.Configuration.EnvironmentVariables and
// Microsoft.AspNetCore 10.0.15 and dotnet run of the .NET SDK 10.0.404,
// and testdata/oracle holds the program that asked them and their answers,
// which oracle_test.go replays.
//
// It reads only the bytes a request carries. It opens no file, starts no
// program and uses no network: the depguard rule plugin-is-offline in
// .golangci.yml holds the package to an allow list of imports that do none
// of these.
package aspnetcore

import (
	"io"

	"github.com/f-klement/errata/internal/plugin/serve"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// Name is the plugin's name, the key of its kind.
const Name = "aspnetcore"

// Version is the plugin's release as describe writes it, without a v. The
// release sets it with -ldflags "-X <this package>.Version=0.1.0", from the
// tag errata-ext-aspnetcore/v0.1.0 (ADR 0021); a build from source is a
// development build.
var Version = "0.0.0-dev"

// fields are the keys an entry of the kind takes besides errata's, in the
// order errata list prints them.
var fields = []wire.Field{
	{Name: "environment", Type: wire.TypeString},
	{Name: "profile", Type: wire.TypeString},
	{Name: "key", Type: wire.TypeString},
	{Name: "path", Type: wire.TypeString},
	{Name: "connection_string", Type: wire.TypeString},
	{Name: "part", Type: wire.TypeString},
	{Name: "launch", Type: wire.TypeString},
}

// Main answers the one request in stdin on stdout, as the plugin's main
// does, and returns the status to exit with (serve.Kind.Main).
func Main(stdin io.Reader, stdout, stderr io.Writer) int { return served().Main(stdin, stdout, stderr) }

// Respond reads one request and returns the reply to write
// (serve.Kind.Respond).
func Respond(request []byte) ([]byte, error) { return served().Respond(request) }

// served is the plugin as package serve answers for it, at Version. It
// speaks protocol 3 alone: below it there are no searches, and without
// them errata sends no appsettings file but the entry's.
func served() serve.Kind[spec] {
	return serve.Kind[spec]{Name: Name, Version: Version, Speaks: []int{wire.Protocol3}, Where: wire.WhereFile, Fields: fields,
		Parse: parseSpec, Written: spec.written, Description: describe, Extract: extract}
}

// describe is the description of an entry of spec s: values that may be
// not literal, and the searches for the files the application reads
// beside appsettings.json, from the entry's directory. In an environment
// the entry names, the environment's file; with a profile,
// Properties/launchSettings.json and every appsettings.*.json, since the
// profile names the environment. The names do not fold: ASP.NET Core opens
// each by its own bytes on Linux. An entry of launch reads its
// launchSettings.json alone.
func describe(s spec) wire.Description {
	d := wire.Description{Label: s.label(), NotLiteral: true}
	switch {
	case s.launch != nil:
	case s.profile != nil:
		d.Searches = []wire.Search{{Names: []string{launchName}, Patterns: []string{"appsettings.*.json"}}}
	default:
		d.Searches = []wire.Search{{Names: []string{envFile(s.environment)}}}
	}
	return d
}

// envFile is the name of environment's appsettings file.
func envFile(environment string) string { return "appsettings." + environment + ".json" }

// extract replies to an extract request with the values the spec selects,
// in the order of their keys; with an error when a file does not parse or
// the run it describes is one errata cannot read; and with no value,
// saying why, when the files set nothing the spec selects.
func extract(s spec, req wire.ExtractRequest) wire.ExtractReply {
	values, err := s.read(req)
	return serve.Reply(values, err, req.Files, func() string { return s.nothing(req.Files) })
}
