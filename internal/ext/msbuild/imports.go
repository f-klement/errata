package msbuild

import (
	"fmt"
	"path"
	"slices"
	"strconv"
	"strings"
)

// importElement evaluates an Import: an SDK's props or targets, an import
// of MSBuild's own files, or each file its Project lists, in order. MSBuild
// reads a file it has imported once, and passes over a second import of
// it.
func (p *project) importElement(file string, n *node, maybe string) {
	maybe, ok := p.when(file, n, maybe)
	if !ok {
		return
	}
	proj, _ := n.get("Project")
	if sdk, ok := n.get("Sdk"); ok {
		p.sdkImport(sdk.value, proj.value, maybe)
		return
	}
	if !proj.plain {
		p.makeOpaque(fmt.Sprintf("the import at %s:%d, whose Project holds a tab or a line end", file, n.line))
		return
	}
	for _, raw := range appendList(nil, proj.value) {
		if p.err != nil {
			return
		}
		p.importPath(file, n.line, raw, maybe)
	}
}

// sdkImport evaluates <Import Project="Sdk.props" Sdk="..."/> and its
// targets twin, which import the SDK's files and, with them,
// Directory.Build.props or Directory.Build.targets.
func (p *project) sdkImport(sdk, project string, maybe string) {
	p.toolset = append(p.toolset, "the SDK "+strconv.Quote(sdk))
	switch strings.ToLower(path.Base(strings.ReplaceAll(project, `\`, "/"))) {
	case "sdk.props":
		p.implicitProps(maybe)
	case "sdk.targets":
		p.implicitTargets(maybe)
	}
}

// toolsetRoots start the path of an import of MSBuild's own files, which
// lie outside the repository, as a project written before SDKs imports
// them.
var toolsetRoots = []string{"$(msbuildtoolspath)", "$(msbuildbinpath)", "$(msbuildextensionspath", "$(msbuildsdkspath)"}

// commonTargets are the toolset's targets that import Microsoft.Common.targets,
// which imports Directory.Build.targets.
var commonTargets = []string{"microsoft.common.targets", "microsoft.csharp.targets", "microsoft.visualbasic.targets", "microsoft.fsharp.targets"}

// importPath evaluates the import of raw, one path of an Import's Project
// in file at line.
func (p *project) importPath(file string, line int, raw, maybe string) {
	if toolset(raw) {
		p.toolset = append(p.toolset, "the import "+strconv.Quote(raw))
		base := strings.ToLower(path.Base(strings.ReplaceAll(raw, `\`, "/")))
		switch {
		case base == "microsoft.common.props":
			p.implicitProps(maybe)
		case slices.Contains(commonTargets, base):
			p.implicitTargets(maybe)
		}
		return
	}
	target, why := p.resolve(file, raw)
	if _, ok := p.fs.data[target]; why == "" && !ok {
		why = "errata does not send " + target + ": it sends the project, the files MSBuild imports implicitly, and the files the entry's imports name; " + addTo(target)
	}
	if why != "" {
		p.makeOpaque(fmt.Sprintf("the import %s at %s:%d, which errata cannot read: %s", strconv.Quote(raw), file, line, why))
		return
	}
	p.importFile(target, maybe)
}

// addTo is the advice for target, a file errata does not send: to add
// it to imports, or, when the field would refuse that entry (importPath),
// that imports cannot list it.
func addTo(target string) string {
	if err := importPath(target); err != nil {
		return "imports cannot list it, since " + target + " " + err.Error()
	}
	return "add " + target + " to imports"
}

// toolset reports whether raw names a file of MSBuild's own.
func toolset(raw string) bool {
	l := strings.ToLower(raw)
	for _, r := range toolsetRoots {
		if strings.HasPrefix(l, r) {
			return true
		}
	}
	return false
}

// importFile evaluates the elements of the file at target, unless the
// project has imported it already.
func (p *project) importFile(target, maybe string) {
	if p.imported[target] {
		return
	}
	p.imported[target] = true
	root, err := p.fs.doc(target)
	if err != nil {
		p.err = err
		return
	}
	p.body(target, root.kids, maybe)
}

// switches are the properties that turn an implicit import off or move it:
// on, which MSBuild compares with true, and paths, any of which the files
// may set to choose another file. after names the file MSBuild imports
// right after the implicit one, which that file may set itself.
type switches struct {
	name  string
	on    string
	paths []string
	after string
}

var (
	buildProps = switches{name: "Directory.Build.props", on: "ImportDirectoryBuildProps", after: "CustomAfterDirectoryBuildProps",
		paths: []string{"DirectoryBuildPropsPath", "_DirectoryBuildPropsFile", "_DirectoryBuildPropsBasePath", "CustomBeforeDirectoryBuildProps", "CustomAfterDirectoryBuildProps"}}
	packagesProps = switches{name: "Directory.Packages.props", on: "ImportDirectoryPackagesProps",
		paths: []string{"DirectoryPackagesPropsPath", "_DirectoryPackagesPropsFile", "_DirectoryPackagesPropsBasePath"}}
	buildTargets = switches{name: "Directory.Build.targets", on: "ImportDirectoryBuildTargets", after: "CustomAfterDirectoryBuildTargets",
		paths: []string{"DirectoryBuildTargetsPath", "_DirectoryBuildTargetsFile", "_DirectoryBuildTargetsBasePath", "CustomBeforeDirectoryBuildTargets", "CustomAfterDirectoryBuildTargets"}}
)

// implicitProps imports, once, what Microsoft.Common.props imports in
// order: Directory.Build.props (:34), the project's extension props under
// obj/ (:74), and NuGet.props (:127), which imports Directory.Packages.props
// at its end. NuGet.props then sets CentralPackageVersionsFileImported to true, in no
// file of the entry (NuGet.props:37 to 39, NuGet.Client 7.9.0.83).
func (p *project) implicitProps(maybe string) {
	if p.propsDone {
		return
	}
	p.propsDone = true
	p.implicit(buildProps, maybe)
	p.extensions(extensionProps, maybe)
	if f, why := p.implicit(packagesProps, maybe); f != "" {
		p.props[lower(fileImported)] = &pval{name: fileImported, text: "true", why: why}
	}
	p.steered()
}

// fileImported is the property NuGet.props sets once it has imported a
// Directory.Packages.props, which NuGet.targets reads to turn central
// management on.
const fileImported = "CentralPackageVersionsFileImported"

// implicitTargets imports, once, what Microsoft.Common.targets imports in
// order: Microsoft.Common.CurrentVersion.targets (:22), which imports the
// project's .user file (:30), the project's extension targets under obj/
// (:42), and Directory.Build.targets (:60). The toolset's targets rewrite
// some properties before that import and after it, so their values on
// either side are not literal.
func (p *project) implicitTargets(maybe string) {
	if p.tgtsDone {
		return
	}
	p.tgtsDone = true
	p.user(maybe)
	p.rewrite()
	p.extensions(extensionTargets, maybe)
	p.implicit(buildTargets, maybe)
	p.rewrite()
	p.steered()
}

// responses notes a response file MSBuild reads from the repository before
// it evaluates the project: MSBuild.rsp in the project's directory, and
// Directory.Build.rsp there or in the nearest directory above it, whose
// switches come first, so MSBuild.rsp's -p: wins over Directory.Build.rsp's
// (MSBuild 18.9.15 gives MSBuild.rsp's value with both beside a project). A
// -p:, /p: or -property: switch there sets a global property, which no
// file's assignment overrides, so where either file is, no value is
// literal; errata does not read the file, as any of its switches may set
// one. MSBuild finds neither name in another case on Linux, where the file
// system keeps case, and finds both on a file system that ignores it, as
// Windows' and macOS's do by default, so such a file counts too. The
// plugin's searches have errata send each one that exists, in any case.
func (p *project) responses() {
	dir := path.Dir(p.path)
	f, other := p.fs.at(path.Join(dir, "MSBuild.rsp"))
	if f == "" && other == "" {
		f, other = p.fs.above(dir, "Directory.Build.rsp")
	}
	const sets = ": its -p: switches set global properties, which override every file's value"
	switch {
	case f != "":
		p.global = "MSBuild reads the response file " + f + " before it evaluates the project" + sets
	case other != "":
		p.global = "MSBuild reads " + other + " as a response file where the file system ignores case, as Windows' and macOS's do by default" + sets
	}
}

// steering are the properties that select the path of an import in the
// .NET SDK 10.0.404's props and targets, besides the ones implicit and
// extensions follow: each named anywhere in an import's Project, such as
// LanguageTargets or CustomAfterMicrosoftCommonTargets, and each named in
// the value the SDK assigns one of those, such as PublishProfile, from
// which Microsoft.NET.Sdk.ImportPublishProfile.targets:19 to 21 computes
// WebPublishProfileFile, the path of a committed
// Properties/PublishProfiles/<name>.pubxml. A file that sets one makes
// MSBuild import a file it names, which may be one of the repository's,
// in place of the toolset's or beside it.
var steering = []string{
	"AfterMicrosoftNETSdkTargets", "AfterMicrosoftNetSdkProps",
	"AfterTargetFrameworkInferenceTargets", "AlternateCommonProps", "AppDesignerFolder",
	"ArtifactsProjectName", "BeforeMicrosoftNETSdkTargets", "BeforeTargetFrameworkInferenceTargets",
	"CSharpCoreTargetsPath", "CSharpDesignTimeTargetsPath", "CSharpTargetsPath",
	"CodeAnalysisTargets", "CommonTargetsPath", "CustomAfterBlazorWebAssemblySdkTargets",
	"CustomAfterMicrosoftCSharpTargets", "CustomAfterMicrosoftCommonCrossTargetingTargets",
	"CustomAfterMicrosoftCommonProps", "CustomAfterMicrosoftCommonTargets",
	"CustomAfterMicrosoftVisualBasicTargets", "CustomAfterRazorSdkTargets",
	"CustomAfterStaticWebAssetsSdkTargets", "CustomBeforeBlazorWebAssemblySdkTargets",
	"CustomBeforeMicrosoftCSharpTargets", "CustomBeforeMicrosoftCommonCrossTargetingTargets",
	"CustomBeforeMicrosoftCommonProps", "CustomBeforeMicrosoftCommonTargets",
	"CustomBeforeMicrosoftVisualBasicTargets", "CustomBeforeRazorSdkTargets",
	"CustomBeforeStaticWebAssetsSdkTargets", "FSharpDesignTimeTargetsPath", "FSharpLanguageTargets",
	"FSharpOverridesTargetsShim", "FSharpPropsShim", "FSharpTargetsShim", "ILCompilerTargetsPath",
	"ILLinkTargetsPath", "LanguageTargets", "MSBuildExtensionsPath", "MSBuildExtensionsPath32",
	"MSBuildSDKsPath", "MSBuildUserExtensionsPath", "MSBuildWebTargetsPath",
	"MSBuildWorkerTargetsPath", "MicrosoftNETBuildExtensionsTargets", "MsAppxPackageTargets",
	"MsTestToolsTargets", "NETCoreSdkBundledCliToolsProps",
	"NETCoreSdkBundledMSBuildInformationProps", "NETCoreSdkBundledVersionsProps", "NETCoreSdkVersion",
	"NetFrameworkPropsPath", "NetFrameworkTargetsPath", "NuGetBuildTasksPackTargets",
	"NuGetPackageRoot", "NuGetPropsFile", "NuGetRestoreTargets",
	"ProjectExtensionsPathForSpecifiedProject", "PublishProfile", "PublishProfileFullPath",
	"PublishProfileName", "PublishProtocol", "RazorDesignTimeTargets", "RazorSdkCurrentVersionProps",
	"RazorSdkCurrentVersionTargets", "ReportingServicesTargets", "RoslynTargetsPath",
	"StaticWebAssetsSdkCurrentVersionProps", "StaticWebAssetsSdkCurrentVersionTargets",
	"VSTestTargets", "VisualBasicCoreTargetsPath", "VisualBasicDesignTimeTargetsPath",
	"VisualBasicTargetsPath", "VisualStudioVersion", "WebPublishMethod", "WebPublishProfileFile",
	"_BlazorWebAssemblyPropsFile", "_BlazorWebAssemblyTargetsFile",
	"_BlazorWebAssemblyVersionedTargetsFile", "_ComputeTargetsDir", "_ContainersTargetsDir",
	"_CopyTargetsDir", "_DotNetCLIToolTargetsDir", "_PublishProfileDesignerFolder",
	"_PublishProfileRootFolder", "_PublishProfilesDir", "_PublishTargetsDir", "_SourceLinkSdkSubDir",
	"_TransformTargetsDir", "_WebAssemblyPropsFile", "_WebAssemblyTargetsFile",
}

// steered notes each import of the toolset's that a property the files
// set moves: errata does not follow it, and it may set any property,
// before Directory.Build.targets or after it, so every value is not
// literal.
func (p *project) steered() {
	for _, name := range steering {
		if v, ok := p.props[lower(name)]; ok {
			p.makeOpaque(fmt.Sprintf("the toolset's import of $(%s), which %s at %s:%d sets, and errata does not follow", name, v.name, v.file, v.line))
		}
	}
}

// user imports the project's .user file, the project's path with .user
// after it, where it exists, as Microsoft.Common.CurrentVersion.targets:30
// does whatever the files set. MSBuild finds it in exact case where the
// file system keeps case, and in any case where it ignores it.
func (p *project) user(maybe string) {
	name := p.path + ".user"
	if _, ok := p.fs.data[name]; ok {
		p.importFile(name, maybe)
		return
	}
	if other, ok := p.fs.folded[strings.ToLower(name)]; ok {
		p.makeOpaque(fmt.Sprintf("the import of %s, since %s differs from that name in case alone, and MSBuild imports it where the file system ignores case", name, other))
	}
}

// extensionPaths are the properties that move the directory of a
// project's extension files, $(MSBuildProjectExtensionsPath), from obj/
// beside the project: Microsoft.Common.props:50 to 61 computes it from
// BaseIntermediateOutputPath; the SDK's UseArtifactsOutputPath.props:26
// and 27 moves that under ArtifactsPath where UseArtifactsOutput is true;
// and Sdk.props:44 sets it where ProjectToOverrideProjectExtensionsPath
// names the project (dotnet/sdk at bd637bf4).
var extensionPaths = []string{"BaseIntermediateOutputPath", "MSBuildProjectExtensionsPath", "UseArtifactsOutput", "ArtifactsPath", "ProjectToOverrideProjectExtensionsPath"}

// extensionProps and extensionTargets are the imports of a project's
// extension files, $(MSBuildProjectExtensionsPath)$(MSBuildProjectFile).*.props
// and .*.targets, which NuGet's restore and other tools write; their
// names are a project's, which extensions fills in.
var (
	extensionProps   = switches{name: ".*.props", on: "ImportProjectExtensionProps", paths: extensionPaths}
	extensionTargets = switches{name: ".*.targets", on: "ImportProjectExtensionTargets", paths: extensionPaths}
)

// extensions imports the project's extension files of s: each file of the
// request in obj/ beside the project whose name is the project file's, a
// dot, anything, and s's extension, matched in any ASCII case as MSBuild
// matches a wildcard, in the order MSBuild sorts them, ordinal ignoring
// case (Microsoft.Common.props:39 to 43). A property that moves obj/ makes
// it an import errata does not follow.
func (p *project) extensions(s switches, maybe string) {
	ext := strings.TrimPrefix(s.name, ".*")
	s.name = path.Join(path.Dir(p.path), "obj", path.Base(p.path)+s.name)
	maybe, on := p.implicitOn(s, maybe)
	if !on {
		return
	}
	files, why := p.fs.extensionFiles(p.path, ext)
	if why != "" {
		p.makeOpaque("the import of " + s.name + ", since " + why)
		return
	}
	for _, f := range files {
		p.importFile(f, maybe)
	}
}

// implicit imports the nearest file of s's name at or above the project's
// directory, and returns it with why it may not apply; "" when there is
// none or a switch turns the import off. A property that moves the import
// makes it one errata does not follow. The plugin's searches have errata
// send every file of the name at or above the project, so one the request
// lacks is not there.
func (p *project) implicit(s switches, maybe string) (string, string) {
	maybe, on := p.implicitOn(s, maybe)
	if !on {
		return "", ""
	}
	f, other := p.fs.above(path.Dir(p.path), s.name)
	switch {
	case other != "":
		p.makeOpaque(fmt.Sprintf("the import of %s, since %s differs from that name in case alone, and MSBuild imports it where the file system ignores case", s.name, other))
	case f != "":
		p.importFile(f, maybe)
		p.followed(s)
		return f, maybe
	}
	return "", ""
}

// followed notes the import MSBuild makes right after s's file, of the
// file s.after names, when that file has set it: Microsoft.Common.props:36
// imports $(CustomAfterDirectoryBuildProps) right after
// Directory.Build.props, and Microsoft.Common.targets:62
// $(CustomAfterDirectoryBuildTargets) right after Directory.Build.targets,
// whatever their switches say. errata does not follow it, and it may set
// any property.
func (p *project) followed(s switches) {
	if v, ok := p.props[lower(s.after)]; ok {
		p.makeOpaque(fmt.Sprintf("the import after %s of $(%s), which %s at %s:%d sets, and errata does not follow", s.name, s.after, v.name, v.file, v.line))
	}
}

// implicitOn reports whether the implicit import s takes place, as the
// files' switches decide it, and why it may not: an import errata could
// not read before it, which may have set the switches or moved the file,
// or a switch errata cannot decide. A property that moves the import
// makes it one errata does not follow.
func (p *project) implicitOn(s switches, maybe string) (string, bool) {
	if p.opaque != "" {
		why := p.opaque + ", may move or turn off the import of " + s.name
		p.makeOpaque(why)
		maybe = first(maybe, why)
	}
	for _, name := range s.paths {
		if v, ok := p.props[lower(name)]; ok {
			p.makeOpaque(fmt.Sprintf("the import of %s, which %s at %s:%d moves where errata does not follow", s.name, v.name, v.file, v.line))
			return "", false
		}
	}
	v, ok := p.props[lower(s.on)]
	if !ok || v.text == "" {
		return maybe, true
	}
	t := equal(v.text, "true")
	if v.why != "" {
		t = tri{v: undecided, why: v.why}
	}
	return first(maybe, t.why), t.v != isFalse
}

// rootMark starts a path that the expansion of MSBuildThisFileDirectory or
// MSBuildProjectDirectory made, from the top of the repository. XML holds
// no NUL, so no file writes one.
const rootMark = "\x00/"

// resolve is the file of the repository an import's path raw, in file,
// names, or why errata cannot tell which: a property function other than
// GetPathOfFileAbove, a property that is not literal, a wildcard, or a path
// outside the repository.
func (p *project) resolve(file, raw string) (string, string) {
	const above = "$([msbuild]::getpathoffileabove("
	if strings.HasPrefix(strings.ToLower(raw), above) {
		return p.fileAbove(file, raw[len(above):])
	}
	text, why := p.expandAt(raw, file, true)
	switch {
	case why != "":
		return "", why
	case strings.HasSuffix(text, "/") || strings.HasSuffix(text, `\`):
		return "", "a path that ends in a separator, which names a directory, and MSBuild does not load the project (MSB4019)"
	}
	return join(file, text)
}

// fileAbove resolves GetPathOfFileAbove(name, start), whose arguments and
// closing parentheses are args: the nearest file name at or above start,
// the importing file's directory when it is left out. errata searches for
// implicitNames alone in the project's directory and each above it, so
// for another name, or from any other start, it cannot tell whether a
// nearer file is there: imports may send one, never all.
func (p *project) fileAbove(file, args string) (string, string) {
	name, dir, why := p.aboveArgs(file, args)
	switch {
	case why != "":
		return "", why
	case !slices.ContainsFunc(implicitNames, func(n string) bool { return strings.EqualFold(n, name) }):
		return "", "GetPathOfFileAbove of " + name + ", which errata does not search for in each directory above the project, so it cannot tell which is the nearest; it searches there for " + strings.Join(implicitNames, ", ") + " alone"
	case !onChain(dir, path.Dir(p.path)):
		return "", "GetPathOfFileAbove from " + dir + ", which is neither the project's directory nor one above it, where errata searches"
	}
	if f, _ := p.fs.above(dir, name); f != "" {
		return f, ""
	}
	return "", "GetPathOfFileAbove finds no " + name + " at or above " + dir + ", where errata searched for it"
}

// aboveArgs are the name and the start directory of GetPathOfFileAbove in
// file, whose arguments and closing parentheses are args, or why errata
// cannot read them.
func (p *project) aboveArgs(file, args string) (string, string, string) {
	inner, ok := strings.CutSuffix(strings.TrimSpace(args), "))")
	if !ok {
		return "", "", "a property function errata does not read"
	}
	name, start, hasStart := strings.Cut(inner, ",")
	name = unquote(name)
	if name == "" || strings.ContainsAny(name, `$@%/\*?`) {
		return "", "", "GetPathOfFileAbove of a name errata does not read"
	}
	dir, why := p.startDir(file, start, hasStart)
	return name, dir, why
}

// startDir is the directory GetPathOfFileAbove starts from in file: its
// start argument expanded and joined to file's directory, or that
// directory when it has none.
func (p *project) startDir(file, start string, hasStart bool) (string, string) {
	if !hasStart {
		return path.Dir(file), ""
	}
	text, why := p.expandAt(unquote(start), file, true)
	if why != "" {
		return "", why
	}
	return join(file, text)
}

// onChain reports whether dir is projectDir or a directory above it. The
// top is "" as clean names it and "." as path.Dir does.
func onChain(dir, projectDir string) bool {
	return dir == "" || dir == "." || dir == projectDir || strings.HasPrefix(projectDir, dir+"/")
}

// unquote is s without the white space around it and one pair of the
// quotes MSBuild takes around a property function's argument.
func unquote(s string) string {
	s = strings.TrimSpace(s)
	if len(s) >= 2 && strings.ContainsRune("'\"`", rune(s[0])) && s[len(s)-1] == s[0] {
		return s[1 : len(s)-1]
	}
	return s
}

// join is the file of the repository text names, read from file's
// directory unless text starts at the top, or why it is none: a wildcard,
// an absolute path, or a path above the top.
func join(file, text string) (string, string) {
	text = strings.ReplaceAll(text, `\`, "/")
	base := path.Dir(file)
	if rest, ok := strings.CutPrefix(text, rootMark); ok {
		text, base = rest, "."
	}
	switch {
	case strings.ContainsAny(text, "*?\x00;"):
		return "", "a wildcard or a list, which errata does not expand"
	case strings.HasPrefix(text, "/") || len(text) > 1 && text[1] == ':':
		return "", "an absolute path, outside the repository"
	}
	return clean(base + "/" + text)
}

// clean is the path p names with its . and .. resolved, or why it is none:
// a path above the top.
func clean(p string) (string, string) {
	var parts []string
	for _, s := range strings.Split(p, "/") {
		switch s {
		case "", ".":
		case "..":
			if len(parts) == 0 {
				return "", "a path above the top of the repository"
			}
			parts = parts[:len(parts)-1]
		default:
			parts = append(parts, s)
		}
	}
	return path.Join(parts...), ""
}
