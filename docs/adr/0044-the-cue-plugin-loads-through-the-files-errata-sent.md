# The CUE plugin loads through the files errata sent

[ADR 0042](0042-an-evaluator-plugin-stays-offline-by-guards.md) confines `errata-ext-jsonnet`, and
says `errata-ext-cue` (#405) follows it. cuelang.org/go reaches out in more ways than go-jsonnet:
its loader reads the machine's file system and its working directory, fetches modules from a
registry, reads `CUE_EXPERIMENT`, `CUE_DEBUG` and the registry's variables, and its context
registers an injection that reads files for `@extern(embed)` and the tool packages that run
programs and requests for `cue cmd`. This record is how the CUE plugin is confined. What 0042
says of the import rule, the offline rows, the bounds and what a value is holds here unchanged.

## Its own import rule and its own rows

`internal/ext/cue` is held to `cue-evaluates`, an allow list that names every package it imports.
It names `os`, for `os.LookupEnv` alone, which a test of the package's source holds. The rows of
`cmd/errata-ext-cue/testdata/beyond-offline.txt` name what the plugin links beyond the offline set,
with a paragraph on why each group stays shut.

## Guards

Each guard has a test that was seen failing on a planted break:

- Every load is configured in one function, `newConfig`, which a test of the package's source
  holds: an `fs.FS` of the files errata sent, a directory in it, a registry that refuses every
  module, an empty environment, and a parse hook. With a file system given, the loader reads no
  file of the machine; with a registry given, it builds no registry client and reads no
  registry variable. The hook refuses a parse without a source, which the parser would read
  from the machine by name.
- The file system answers only what errata looked at. A file errata sent is read; a path errata
  searched for and the repository lacks is missing; a directory errata listed lists what errata
  sent there. Anything else, such as the directory of an import `imports` does not name, makes
  the value unknown, naming the directory to add. A path the repository holds in another case
  alone is unknown, as in 0042. The file system's top is the repository's, so a directory
  `cue.mod/local-module.cue` replaces a dependency with is refused when it is absolute or climbs
  above that top: the loader would clean it into one of the repository's own directories, where
  the command reads one of the machine's. A Windows drive or UNC share is refused as absolute,
  though the loader here joins it under the module's root as the command does on Linux: errata
  does not know where the pipeline runs the command.
- Every file `cue export` reads is inspected, those an `@if` leaves out among them: one that
  holds `@extern` or `@embed` is refused, since the embed injection cuecontext adds would read
  the file it names, and one that holds `@if` or `@tag` is unknown unless the spec gives `tags`,
  since what it evaluates to depends on the `-t` arguments. A file the command never reads, of
  another package or named `_test.cue` or `_tool.cue`, refuses nothing.
- The plugin refuses to read when `CUE_EXPERIMENT` or `CUE_DEBUG` is set, each of which changes
  what cuelang.org/go evaluates. errata passes a plugin neither, so this holds only a plugin run
  by hand.
- The package never imports `tools/flow`, which alone runs a tool task, and calls
  `cuecontext.New` with no option, so it adds no interpreter. The test of the source holds both.

## What the search cannot see

A search walks up from a directory, but the plugin does not learn where it stopped, and a
directory matched by a pattern is not sent. Protocol 7's `not_dirs` names a `cue.mod` that is a
file, so the plugin reads it as the command does: the root of a module with no `module.cue`. The
entry's own search also names a path through `cue.mod/module.cue`, which only `not_dirs` can
answer, so the plugin learns that this walk, and not a walk of `imports`, reached the module's
root. A `cue.mod` directory with no `module.cue` still shows only as the place a walk stopped,
so the plugin refuses a read it could change (`checkRoot` in `load.go`). A package vendored
under `cue.mod/gen`, `usr` or `pkg` still reads as absent unless `imports` names it: no search
can list it without knowing the module's path, and it differs only for a package both in the
module and vendored there, which the command refuses as ambiguous.

## Consequences

cuelang.org/go v0.18.1 is Apache-2.0 and links nineteen modules, each with a row in
`cmd/errata-ext-cue/licences.txt`; the plugin is 28 MB. Adding it moved errata's own requirement
of `github.com/opencontainers/go-digest` to v1.0.1-0.20261015205711-63db54280247 and of
`github.com/rogpeppe/go-internal` to v1.16.1-0.20261005065351-38c169d642f5, the versions
cuelang.org/go requires, so errata's binary, which links go-digest through BuildKit, changes.

A cuelang.org/go release that adds a way to read a file, a variable or the network through a
package the import rule already allows is not refused by the rule. The guards are a list of the
ways it reaches out today, and an upgrade reads its changelog for new ones.
