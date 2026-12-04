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

- A kustomization that names a location errata did not send is refused before Kustomize loads
  it. Kustomize's loader is internal to its module, so the plugin walks every kustomization the
  top one reaches and checks each location it names: resources, components, bases, patches, the
  older `patchesJson6902` and `patchesStrategicMerge`, replacements, generators' files and the
  rest. The walk reads each entry of `generators`, `transformers` and `validators` too, as a file
  sent, a directory sent, or a config written inline, and checks every location the config of a
  builtin plugin names. A test sets each string field of a kustomization, and of each builtin
  plugin's config, to a URL and to a git address, and holds Kustomize to never reaching either.
- A location holding `://`, or one with an `http` or `https` scheme, is refused as a URL before
  the walk joins it to a path. `path.Join` folds `http://host/x` to `http:/host/x`, so a URL used to
  pass when a file was sent under that folded path, and Kustomize then fetched the URL.
- A location in a shape Kustomize reads as a git address (a `git::` prefix, a user before `@`, or
  `github.com/` with no scheme) is refused as one, even when a directory of that name was sent,
  since Kustomize tries git first. A vendored base takes a path that starts with `./`.
- A kustomization with `helmCharts`, or a `HelmChartInflationGenerator` config, is refused, since
  Kustomize would fetch and run Helm.
- `lookup`, Helm's one template function that reads a cluster, is replaced through
  `CustomTemplateFuncs` with one that fails the render.
- A chart whose `Chart.yaml` names a dependency its `charts/` directory does not hold is refused.
  Helm leaves such a dependency out without a word, so the render would succeed with objects
  missing.
- Helm's check of `values.schema.json` compiles the schema with loaders of its own: one fetches
  over HTTP through a transport of its own, and one reads any file of the machine. The plugin
  skips Helm's check and runs the same check with a loader that refuses every `$ref` outside the
  schema itself, the metaschemas, which the validator embeds, aside.
- Before a render, the plugin puts a transport that refuses every request in place of
  `http.DefaultTransport`, which Kustomize's loader uses, so a request a guard missed fails
  without a dial. It also empties `PATH`, so no `git` is found, and points `HTTP_PROXY` and
  `HTTPS_PROXY` at a closed port. The proxy alone did not stop a request: Go never proxies one to
  the loopback address, so a review reached a server there by four routes the walk then missed.
  Each of the four is a test against a server on the loopback address, once through the walk and
  once around it. A test renders a chart and a kustomization in a network namespace with no
  network, through the test runner.
- The package names nothing of `os` and `net/http` but `os.Setenv` and `http.DefaultTransport`,
  `Request` and `Response`, and only `offline.go` imports either, which a test of the package's
  source holds. `kubernetes-renders` admits both packages whole, so the test, not the rule,
  stops an `os.Open` or an `exec` call.

## Consequences

The plugin binary is 39.8 MB stripped, against 4.8 MB for `errata-ext-hcl`; it links 68 modules,
each with a licence row in `cmd/errata-ext-kubernetes/licences.txt`. errata's own binary is
unchanged: only the plugin's module graph holds Helm and Kustomize.

A Helm or Kustomize release that adds a way to reach the network, such as a new template function
or a new kind of remote location, is not refused by the import rule if it reuses packages already
linked. The guards are a list of the ways the libraries reach out today, and an upgrade of either
library reads its changelog for new ones.
