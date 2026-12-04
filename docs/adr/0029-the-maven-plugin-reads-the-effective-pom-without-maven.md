# The maven plugin reads the effective POM without Maven

A rule about a Maven build asks for the value Maven uses, not the text one pom.xml holds: the
version a child inherits from its parent, a `${guava.version}` a parent's properties set, a
dependency's version that dependencyManagement or an imported BOM supplies. The `xml` kind reads
one file as written, so it gives none of these. Running Maven would, but Maven downloads parents,
BOMs and plugins from a repository, reads `settings.xml` and the environment, and needs a JDK; a
check that runs it is no longer offline, and its answer depends on the machine. This record says
how the `maven` plugin (#63) works the effective value out from the files errata sends, and where
it refuses instead.

The plugin follows Maven 3.9.11's model builder, read from its source: `DefaultModelBuilder`
(the parent chain, `readParentLocally`, and the order of the steps), `DefaultInheritanceAssembler`
with `MavenModelMerger` and `ModelMerger` (what a child inherits and how lists merge),
`AbstractStringBasedModelInterpolator` (the sources `${...}` reads, in order), and
`DefaultDependencyManagementImporter` (BOM imports), with `MavenCli` for `.mvn/maven.config`.
Where errata cannot know what Maven would do, the value is not literal or the rule is unknown;
the plugin never guesses a value.

## A plugin, offline, over the XML parse errata already has

The kind ships as a plugin
([ADR 0020](0020-a-plugin-is-an-executable-errata-speaks-to-over-stdin-and-stdout.md)), so
errata's binary carries none of it. It reads only the files the entry names: the POM a path asks
about, and the POMs and `maven.config` files listed under `context`, which give no values of
their own. It runs no program and opens no connection.

It parses with the parser the `xml` kind uses, which moves below core as `core/xmlparse` for
this, so both kinds count elements, lines and the node limit the same way. A POM Maven would read
otherwise than that parser is refused: an element with a namespace prefix, since Maven reads
`<p:version>` as an element of that whole name; an element written twice where Maven keeps one;
text where Maven reads elements.

## What a value may come from

`${...}` reads, in Maven's order: the fields of the project (`project.*`, and the deprecated
`pom.*`); the user properties `-D` sets in a `maven.config` the entry sends; then the model's
properties, a child's over its parent's. `env.*`, `settings.*` and `session.*` come from the
machine and are not literal. So is a `maven.config` value that holds `${`: Maven expands it
against the other `-D` values and the JVM's system properties before it builds the model, and
errata sees neither. So are `${revision}`, `${sha1}` and `${changelist}`, the CI friendly
versions, which a build sets on its command line over the POM's default. A cycle, or an expression
nested more than 100 deep, makes the rule unknown with the chain it followed.

Command line `-D` arguments and `settings.xml` profiles are never sent, so a value they could
change is one errata cannot see. The plugin does not claim to: the reference says so, and a rule
whose build passes `-Dguava.version=...` asks about a value its files do not hold.

## The parent chain is read where Maven reads it locally

A parent is the POM at its `relativePath`, `../pom.xml` when the element sets none, but only when
that file's raw groupId, artifactId and version match the parent element and its packaging is
`pom`, as `readParentLocally` checks; otherwise Maven reads the parent from a repository. A parent
outside the repository, one at an empty `relativePath`, one the entry did not send, and one named
by a version range, make the rule unknown, naming the parent's coordinates and where errata looked.
The refusal is lazy: a path that reads nothing the parent could set, such as the child's own
`artifactId`, still has its value.

A child's dependency replaces its parent's only when their groupId, artifactId, type and
classifier agree as written. Two dependencies of one artifact under keys Maven does not merge,
such as one with an empty `<classifier/>` and one without, in one POM or across a parent, both stay
in the effective POM, and Maven 3.9.11 builds with the higher version of the two, in whichever
order they come. errata compares the dependencies of the effective list by their coordinates once
expanded, an empty classifier dropped, and none of a group of two or more is literal. Under
`dependencyManagement` the two keys stay apart, as Maven's management key keeps them.

Build plugins merge by groupId and artifactId as written too. Two that are one key only once
expanded, such as `${cp}` and `maven-compiler-plugin`, both stay in the interpolated model, and
Maven 3.9.11 builds with the later one, a child's over its parent's, where for dependencies it
takes the higher version. errata groups the build plugins as it groups the dependencies, and none
of a group of two or more is literal. Of two `pluginManagement` entries that are one key only once
expanded, the later one manages the plugin, where under `dependencyManagement` the first entry
wins; a build plugin's version that such entries manage is not literal.

## Profiles and inherited plugins make a value uncertain

Whether a profile is active depends on the JDK, the operating system, a property or a file on
the machine that runs Maven. A value a profile can change is therefore not literal. For a property
or a module, the profile's own value comes after it with the condition
`profile "<id>" of <file> is active`; a dependency or a plugin that a profile declares again is
not literal, and the profile's entry is not listed beside it. errata matches the two by their
coordinates once expanded. Maven merges a profile on the coordinates as written, and where only
their expansions agree it keeps both entries. Maven 3.9.11 then builds with the higher version of
the two dependencies, the profile's or the POM's, and a managed version comes from the first entry,
the POM's. So the POM's value is not literal either way. In a list of dependencies an empty `<classifier/>` and none are one
artifact; under `dependencyManagement` they are two keys. A profile's entry whose coordinates
errata cannot expand is refused. The profiles of an imported BOM
count too, since Maven builds a BOM with the build's profiles active, and so does a profile of
the importer that manages a key a BOM supplies, since Maven puts the profile's entry in before it
imports. A profile that imports a BOM is refused for the managed dependencies, since errata cannot list what
it adds. A parent's plugin that sets `inherited`, on itself or an execution, is refused for the
child's plugins: Maven's merge of it depends on details errata does not repeat.

## Managed versions come from the nearest POM, then the BOMs in order

A dependency or plugin with no version takes it from `dependencyManagement` or
`pluginManagement`, the nearest POM's first, keyed by the coordinates after interpolation. Then
come the BOMs a `<scope>import</scope>` names, in the order they are written, the first that
manages the key winning, as `DefaultDependencyManagementImporter` merges them. A BOM is a POM the
entry sent whose effective coordinates are the import's; one not sent, or one two POMs match, makes
the rule unknown, and so does a cycle of imports. A plugin version that nothing sets is the
version Maven's own super POM and lifecycle pick, which depend on the Maven release: it is not
literal, with no text, at the plugin. A dependency with no version anywhere is a build Maven
refuses, and the rule is unknown.

## The dependency kind reads pom.xml and its parents' dependencies

The `dependency` kind gains a `pom.xml` reader, one line in its table. It reads the versions of
`dependencies` and `dependencyManagement` that name the package, `${...}` expanded from that
file's properties and project fields alone. A version from anywhere else, a parent, a profile or
the CI friendly properties, is not literal and stays as written, and so is the version of a
dependency that a profile of the file declares again in the same list; the `maven` plugin is the
reader for the effective version.

A dependency's version in `dependencies` is not literal either when another declaration of its
artifact stands beside it, in the file or in a parent, as the plugin groups them. A parent can do
that to a child whose file shows nothing of it, so the reader follows the parent chain as Maven
does locally, the same rules as the plugin's: `relativePath`, `../pom.xml` by default, the
`pom.xml` of a directory, the coordinates as written and packaging `pom`. It reads the parents only
for a version that would otherwise be literal, and only their `dependencies`, each profile's too;
a field of a parent's dependency that holds `${` may be anything, since the child's properties
come first in its expansion. Where Maven would read the parent from a repository (an empty
`relativePath`, a version range, a POM that is not there or is another), and for a cycle or a chain
over 32 deep, the reader refuses: errata cannot tell whether the parent declares the artifact
again (owner, 2026-12-01). The two packages share no code for it, since a plugin links none of
errata's readers and a reader none of the plugins (docs/architecture.md).
