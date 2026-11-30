# The Kubernetes plugin stays offline by guards

errata's plugins built from this repository are held to `plugin-is-offline`, a depguard allow list
of packages that open no file, start no program and use no network, and a test of each plugin's
`cmd` directory holds every package it links to the same set
([ADR 0020](0020-a-plugin-is-an-executable-errata-speaks-to-over-stdin-and-stdout.md)).
`errata-ext-kubernetes` renders Helm charts and kustomizations in process with Helm v4's and
Kustomize's Go libraries ([ADR 0023](0023-a-provider-is-a-plugin-that-speaks-protocol-2.md)), and
those libraries link `net/http`, `os/exec` and the file system: Helm to fetch chart dependencies
and to read a cluster in `lookup`, Kustomize to fetch remote bases over HTTP and to run `git`. No
allow list of offline packages can hold them. The owner decided on 2026-11-27 how the plugin
stays offline instead.

## Its own import rule

`internal/ext/kubernetes` is taken out of `plugin-is-offline` and held to `kubernetes-renders`,
an allow list that names every package it imports: a few standard ones, `wire`, and the Helm,
Kustomize and YAML packages it calls. The test `TestNoLinkedPackageReachesBeyondTheList` of
`cmd/errata-ext-kubernetes` lists, for every package the plugin links on every platform errata
ships for, each import outside the offline set, and holds the list to
`testdata/beyond-offline.txt` in both directions. A new import of the network, a program or a file,
in errata's code or in a dependency's next version, fails that test until a person reads it and
adds its row.

## Guards in place of the import rule

The packages that can reach the network stay linked, so the plugin refuses what would reach it,
before the library does. Each guard has a test that was seen failing on a planted break:

- A kustomization that names a location errata did not send, a URL or a git address among them,
  is refused before Kustomize loads it. Kustomize's loader is internal to its module, so the
  plugin walks every kustomization the top one reaches and checks each location it names:
  resources, components, bases, patches, replacements, generators' files and the rest. A
  kustomization with `helmCharts` is refused, since Kustomize would fetch and run Helm.
- `lookup`, Helm's one template function that reads a cluster, is replaced through
  `CustomTemplateFuncs` with one that fails the render.
- A chart whose `Chart.yaml` names a dependency its `charts/` directory does not hold is refused.
  Helm leaves such a dependency out without a word, so the render would succeed with objects
  missing.
- Before a render, the plugin empties `PATH`, so no `git` is found, and points `HTTP_PROXY` and
  `HTTPS_PROXY` at a closed port on the loopback address, so a request a guard missed fails on the
  machine. A test renders a chart and a kustomization in a network namespace with no network,
  through the test runner.

## Consequences

The plugin binary is 39.8 MB stripped, against 4.8 MB for `errata-ext-hcl`; it links 68 modules,
each with a licence row in `cmd/errata-ext-kubernetes/licences.txt`. errata's own binary is
unchanged: only the plugin's module graph holds Helm and Kustomize.

A Helm or Kustomize release that adds a way to reach the network, such as a new template function
or a new kind of remote location, is not refused by the import rule if it reuses packages already
linked. The guards are a list of the ways the libraries reach out today, and an upgrade of either
library reads its changelog for new ones.
