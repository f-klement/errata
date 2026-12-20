// Package msbuild is the MSBuild extractor plugin, errata-ext-msbuild. It
// provides one kind, msbuild, which reads a .NET project file (.csproj,
// .fsproj, .vbproj or another file whose extension ends in proj) the way
// MSBuild evaluates it, without running MSBuild: a property's value after
// every PropertyGroup, Import, Choose and condition in MSBuild's order,
// with Directory.Build.props before the project and Directory.Build.targets
// after it, or a package's version from its PackageReference, through
// Directory.Packages.props when the project manages versions centrally. It
// speaks plugin protocol 3 (docs/plugin-protocol.md) through package wire,
// one request a run, and its searches have errata send the files MSBuild
// imports implicitly (searches), and the files the spec's imports name,
// which a project imports by its own Import (spec.search).
//
// The implicit imports come in MSBuild's order. Before the body:
// Directory.Build.props, the project's extension props
// obj/<project file>.*.props, then Directory.Packages.props. After it: the
// project's .user file, its extension targets obj/<project file>.*.targets,
// then Directory.Build.targets. An extension wildcard matches in any case
// and its files are imported sorted by .NET's ordinal comparison ignoring
// case.
//
// A value MSBuild computes from what errata cannot see is returned as the
// file wrote it and marked not literal: a property function, a property no
// file of the entry sets, which the environment, a global property or an
// SDK may, a condition errata cannot decide from literal values alone, an
// import of a file the entry does not hold, an implicit import a property
// moves (BaseIntermediateOutputPath for obj/, LanguageTargets or
// CustomAfterMicrosoftCommonTargets for the toolset's own), a property the
// toolset's targets set again whatever the files set, such as OutputPath,
// or fill where a file sets it empty, such as AssemblyName, and every value
// of a project MSBuild reads a response file for, MSBuild.rsp or
// Directory.Build.rsp, whose -p: switches override every file, or a file
// errata sent whose name the kind cannot place (strays). A property an SDK
// may set and no file of the entry does is unknown, naming the SDK.
//
// The order and the rules follow MSBuild v18.12.2, NuGet.Client 7.9.0.83
// and dotnet/sdk at bd637bf4 (release/10.0.1xx): Evaluator.cs for the
// passes, ProjectParser.cs for the attributes each element takes and their
// case, Microsoft.Common.props, Microsoft.Common.targets and
// Microsoft.Common.CurrentVersion.targets for the implicit imports and
// their switches, NuGet.props and NuGet.targets for
// Directory.Packages.props, ManagePackageVersionsCentrally,
// VersionOverride and GlobalPackageReference, Conditionals/Parser.cs and
// Scanner.cs for a condition's grammar, MultipleComparisonExpressionNode.cs
// for ==, and ConversionUtilities.cs for MSBuild's boolean words. Each
// rule was checked against MSBuild 18.9.15 as the .NET SDK 10.0.404 ships
// it (the image mcr.microsoft.com/dotnet/sdk:10.0).
//
// # Surveying an SDK
//
// The lists rewritten (rewritten.go), filled (filled.go) and steering
// (imports.go) come from a survey of the .NET SDK 10.0.404, which a later
// SDK needs again, and testdata holds each list as the survey wrote it.
// Run it on a copy of the SDK's .props and .targets files, taken from a
// throwaway container of the SDK, outside the repository:
//
//  1. Read every assignment outside a Target: each child of a
//     PropertyGroup in every .props and .targets file under
//     /usr/share/dotnet/sdk/<version>, and in every
//     WorkloadManifest*.targets under /usr/share/dotnet/sdk-manifests,
//     which the workload resolver imports into every SDK project, with its
//     line, its value, and the conditions of the elements around it and
//     its own (2,168 assignments of 1,227 names in 10.0.404). The image
//     installs no workload pack, so the targets of an installed pack lie
//     outside the survey.
//  2. For rewritten, keep each name with an assignment whose conditions,
//     split at each top-level and, hold no test that the name itself
//     equals the empty string, with $(Name), quoted or not, on either
//     side, or that lies under an Otherwise (295 names in 10.0.404,
//     besides 258 starting with _ and 132 ending in DependsOn, which are
//     rewrittenName's rules), and leave out
//     CentralPackageVersionsFileImported, which implicitProps sets as
//     NuGet.props does. Such an assignment may set
//     the name over the files' value whenever its condition holds, so it
//     is a rewrite whatever the condition reads: another property, as
//     LangVersion under EnablePreviewFeatures; the target framework, as
//     TargetPlatformVersion under net10.0-windows; or nothing.
//  3. Check the list against MSBuild: for each test value of 7.0, true,
//     false and x/, each place, the body of an SDK project
//     (Sdk="Microsoft.NET.Sdk") and its Directory.Build.targets, and each
//     target framework, net10.0 and net10.0-windows, set every name of
//     step 1 at once to the value and read them all back with dotnet
//     msbuild -getProperty (one response file). When evaluation fails,
//     drop the names the error quotes as $(Name) and run again, and split
//     the batch in two when it quotes none. Each name that comes back
//     changed must be on the list, a rule's, or in steering or
//     extensionPaths. Setting each name alone misses a rewrite that hangs
//     on another property or on the target framework, which is why step 2
//     reads the conditions instead.
//  4. For filled, keep each name of step 1 that step 2 does not keep, and
//     neither rule covers, less CentralPackageVersionsFileImported (494
//     in 10.0.404): the SDK assigns it only where it is empty, so a file
//     that sets it empty leaves it for the SDK to fill. Set every name on
//     it empty at once in the body of an SDK project at net10.0 and read
//     them back as step 3 does: MSBuild 18.9.15 gave 222 of the 494 a
//     value, AssemblyName, PackageId and Version among them, and left the
//     rest empty, as RootNamespace, which the SDK fills before the body.
//  5. For steering, collect every property named anywhere in the Project
//     of an Import, not only at its start, then every property named in
//     the value of an assignment to one already collected, until none is
//     added: PublishProfile, through PublishProfileName,
//     PublishProfileFullPath and WebPublishProfileFile, selects
//     Properties/PublishProfiles/<name>.pubxml. Leave out the names
//     MSBuild reserves, such as MSBuildThisFileDirectory, and the ones
//     implicit and extensions already follow (90 in 10.0.404).
//
// It reads only the bytes a request carries. It opens no file, starts no
// program and uses no network: the depguard rule plugin-is-offline in
// .golangci.yml holds the package to an allow list of imports that do none
// of these.
package msbuild

import (
	"io"
	"slices"
	"time"

	"github.com/f-klement/errata/internal/plugin/serve"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// Name is the plugin's name, the key of its kind.
const Name = "msbuild"

// Version is the plugin's release as describe writes it, without a v. The
// release sets it with -ldflags "-X <this package>.Version=0.1.0", from the
// tag errata-ext-msbuild/v0.1.0 (ADR 0021); a build from source is a
// development build.
var Version = "0.0.0-dev"

// fields are the keys an entry of the kind takes besides errata's, in the
// order errata list prints them.
var fields = []wire.Field{
	{Name: "property", Type: wire.TypeString},
	{Name: "package", Type: wire.TypeString},
	{Name: "imports", Type: wire.TypeStrings},
}

// Main answers the one request in stdin on stdout, as the plugin's main
// does, and returns the status to exit with (serve.Kind.Main).
func Main(stdin io.Reader, stdout, stderr io.Writer) int { return served().Main(stdin, stdout, stderr) }

// Respond reads one request and returns the reply to write
// (serve.Kind.Respond).
func Respond(request []byte) ([]byte, error) { return served().Respond(request) }

// served is the plugin as package serve answers for it, at Version. It
// speaks protocol 3 alone: protocol 1 has no searches, and without them
// errata sends no implicit import the entry does not list.
func served() serve.Kind[spec] {
	return serve.Kind[spec]{Name: Name, Version: Version, Speaks: []int{wire.Protocol3}, Where: wire.WhereFiles, Fields: fields,
		Parse: parseSpec, Written: spec.written, Description: describe, Extract: extract}
}

// describe is the description of an entry of spec s. Every entry may return
// a value marked not literal, so its description says so, and every entry
// declares the searches, with one more for the files its imports name.
func describe(s spec) wire.Description {
	d := wire.Description{Label: Name, NotLiteral: true, Searches: searches()}
	if more, ok := s.search(); ok {
		d.Searches = append(d.Searches, more)
	}
	return d
}

// extract replies to an extract request with the values the spec selects
// in its files, in the files' order and each file's order; with an error
// when a file does not parse, when the spec selects what has no value, or
// when the files are not read within deadline; and with no value, saying
// so, when the spec selects nothing.
func extract(s spec, req wire.ExtractRequest) wire.ExtractReply {
	expired := time.NewTimer(deadline)
	defer expired.Stop()
	values, err := within(expired.C, req.Files, func() ([]wire.Value, error) { return s.read(req.Files, req.MaxBytes) })
	return serve.Reply(values, err, req.Files, func() string { return s.nothing(req.Files) })
}

// within is what read returns, or an error naming the files and deadline
// when expired fires first (serve.Within).
func within(expired <-chan time.Time, files []wire.File, read func() ([]wire.Value, error)) ([]wire.Value, error) {
	return serve.Within(expired, read, func() error { return serve.Late(filesText(files), deadline) })
}

// filesText names files in a message: the one file's path, or how many.
func filesText(files []wire.File) string { return serve.FilesText(files) }

// implicitNames are the files MSBuild looks for in a project's directory
// and in each above it, the nearest taken: the three it imports
// (Microsoft.Common.props:34, NuGet.props, Microsoft.Common.targets:60)
// and the response file it reads first (responses).
var implicitNames = []string{"Directory.Build.props", "Directory.Packages.props", "Directory.Build.targets", "Directory.Build.rsp"}

// searches are where MSBuild looks for what it reads beside a project
// without the project naming it, from the directory of the entry's file:
// implicitNames there and in each directory above; and there alone
// MSBuild.rsp, the project's .user file and its extension files in obj/
// (Microsoft.Common.CurrentVersion.targets:30 and Microsoft.Common.props:39
// to 43). Each is a pattern with fold, so errata sends a file whose name
// differs in case or normalisation too, as MSBuild finds one where the
// file system ignores case. errata does the search, its checks apply to
// what it finds, and a file the request lacks is not in the repository.
// The entry names its project with file:, which {file} needs.
func searches() []wire.Search {
	return []wire.Search{
		{Names: []string{}, Patterns: slices.Clone(implicitNames), Fold: true, Up: true},
		{Names: []string{}, Patterns: []string{"MSBuild.rsp", wire.FileToken + ".user", "obj/" + wire.FileToken + ".*.props", "obj/" + wire.FileToken + ".*.targets"}, Fold: true},
	}
}

// deadline is how long the plugin reads one extract request's files
// before it refuses them: below wire.ExtractTimeout, errata's 30 s for an
// extract, so the plugin still answers with an error that names the file
// before errata kills it. Tests set it shorter.
var deadline = 20 * time.Second
