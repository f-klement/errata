# An evaluator plugin stays offline by guards

#43 asks errata to read what a Jsonnet or CUE file evaluates to, not what it writes. Each language
has one Go evaluator: go-jsonnet for Jsonnet, cuelang.org/go for CUE. go-jsonnet's own package
imports `os` and `path/filepath` for its `FileImporter`, which reads any path of the machine, so
the package that calls it cannot be held to `plugin-is-offline`, as the Kubernetes plugin's could
not ([ADR 0024](0024-the-kubernetes-plugin-stays-offline-by-guards.md)). The owner decided on
2026-12-21 that both evaluators run, each confined as ADR 0024 confines Helm and Kustomize. This
record is how `errata-ext-jsonnet` (#404) is confined; `errata-ext-cue` (#405) follows it, and
[ADR 0044](0044-the-cue-plugin-loads-through-the-files-errata-sent.md) adds what CUE needs.

## Its own import rule and its own rows

`internal/ext/jsonnet` is taken out of `plugin-is-offline` and held to `jsonnet-evaluates`, an
allow list that names every package it imports. It names no `os`; `runtime` and `runtime/debug`
are there to bound an evaluation. The test `TestNoLinkedPackageReachesBeyondTheList` of
`cmd/errata-ext-jsonnet` holds every package the plugin links to
`testdata/beyond-offline.txt`, so a new import of a file or a program, in errata's code or in
go-jsonnet's next version, fails until a person reads it.

## Guards

Each guard has a test that was seen failing on a planted break:

- Every VM is made in one function, which puts an importer of the files errata sent in place of
  the `FileImporter` before anything evaluates. A test of the package's source holds that no other
  function makes a VM, that the package names nothing of go-jsonnet but what the guard lists, and
  calls no method of a VM but `Importer`, `SetTraceOut`, `ExtVar` and
  `EvaluateAnonymousSnippet`, so no `NativeFunction`, `EvaluateFile` or `FindDependencies`.
- The importer resolves an import in the jsonnet command's order (beside the importing file, then
  each `-J` directory from the right-most) and reads only files errata sent. A candidate errata
  did not look for makes the value unknown, naming what to add to `imports`; a candidate errata
  looked for and the repository lacks is passed over, as jsonnet passes over a missing file. A
  candidate that is a directory or runs through a file fails the import, as it fails jsonnet. A
  candidate the repository holds in another case alone makes the value unknown, since errata
  cannot tell whether the tool's file system ignores case. An absolute path is refused. A test
  compares the importer with go-jsonnet's own `FileImporter` over generated trees.
- Every file imported as code is parsed and walked before it evaluates, and refused where `std` stands as anything
  but `std.name`, where it names `std.thisFile`, and where `std.native` is anything but a call
  `std.native('literal')(...)`. go-jsonnet answers `std.native` of an unregistered name with
  null, so a file that compares it with null learns that errata runs it; the walk refuses that.
  The walk reads every field of each node by reflection, so a node a later go-jsonnet adds is
  walked: go-jsonnet's own walk leaves out the target of `a.b`, which held `std` out of sight.
- An evaluation is bounded: 20 seconds through `serve.Within`, a heap and stack of 512 MiB that a
  watchdog polls, `debug.SetMemoryLimit` at the same cap, a goroutine stack of 256 MiB, and the
  jsonnet command's 500 frames. `std.trace` writes nowhere.

## What a value is

Every value the evaluator produces is literal, as Helm's rendered values are
([ADR 0036](0036-a-plugin-reads-a-providers-render-as-files-under-the-paths-the-objects-came-from.md)):
the evaluation is what the tool computes. The location says how exact it is: the literal's own
line when a walk of the syntax lands on it, otherwise the line of the deepest field the walk
reached. What errata cannot evaluate as the tool would (a top-level argument or external variable
not given, an import errata did not look for, `std.native`, a bound reached) is unknown, never a
value marked not literal. #43's ticket text had marked a placed value not literal; the
orchestrator decided otherwise on 2026-12-21, and #404 records it. #405 takes the same rule: a
concrete CUE value is literal, one that is not concrete unknown.

## Consequences

go-jsonnet v0.22.0 is Apache-2.0 and links `sigs.k8s.io/yaml`, `go.yaml.in/yaml/v2`,
`golang.org/x/crypto` and `golang.org/x/sys`, each with a row in
`cmd/errata-ext-jsonnet/licences.txt`. errata's own binary is unchanged.

A go-jsonnet release that adds a way to read a file or a builtin that reads the machine is not
refused by the import rule if it reuses `os`. The guards are a list of the ways go-jsonnet
reaches out today, and an upgrade reads its changelog for new ones.
