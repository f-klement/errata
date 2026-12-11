# A plugin reads a provider's render as files under the paths the objects came from

A plugin of protocol 1 to 4 reads the files errata sends it, as they are committed
([ADR 0020](0020-a-plugin-is-an-executable-errata-speaks-to-over-stdin-and-stdout.md)). In a GitOps
repository most Kubernetes objects are rendered: a Helm chart's VirtualService names the subset
`{{ .Values.subset }}`, and a kustomization's overlay patches a PrometheusRule that the base
commits with other values. A manifest plugin such as `istio` answers across objects, a subset
that a DestinationRule defines or a host that a Service answers, and on committed text it can only
mark such a value not literal. The `rendered` kind reads one field of a rendered object, with the
`k8s` reader, and none of the answers a plugin gives. The owner decided on 2026-12-09, landing
#317, that a plugin should be able to read a provider's render (#345). This record is that design.

## The entry names a render, as `rendered` does

An entry of a plugin's kind may hold `render`, with the members of a `rendered` entry: `provider`,
`dir` and `settings`. Its `files` are then the sources of the render, and they get every check a
`rendered` entry's files get: they name every file git tracks under `dir`, none that git does not
track, no submodule meets `dir`, and `file` is refused. The code is the `rendered` kind's own,
exported from `internal/rendered` as `CheckSource`, so the two cannot drift: a chart a `rendered`
entry refuses is refused here with the same message, under the plugin's key. The plugin host
cannot import `internal/rendered`, which imports every reader while a reader's tests import the
host, so `internal/provider` holds the entry's `RenderSource` and the interfaces of its render, and
`config` hands the host `CheckSource`.

`render` is one member, not `dir` and `provider` at the top of the entry, because a plugin's fields
share the entry's keys. The python-tool plugin already declares a field `dir`, and a plugin may
declare any name but `file`, `files` and `max_bytes`. One key that holds the render keeps errata's
names apart from the plugin's, and only one name is taken from the plugins.

## Protocol 5 says which plugin reads rendered objects

A render returns Kubernetes objects. A plugin that reads them, `istio` or `prometheus`, can read a
render; `csv` or `python-tool` would read them as their own format and answer from text that is no
file of theirs. errata cannot tell the two apart, so the plugin says so: its describe reply sets
`rendered`. Only then is `render` errata's key, and a plugin that sets `rendered` may declare no
field named `render`.

That member is a new version, 5, by the rule of
[ADR 0030](0030-a-plugin-names-the-files-its-tool-searches-and-errata-sends-them.md#a-new-version-3):
errata decodes a describe reply strictly, so an errata of protocol 4 would refuse a reply that held
`rendered`, and taking the name `render` from every plugin of an earlier version would break one
that declared it. Protocol 5 is protocol 4 with the member; every request and every other reply is
unchanged. `istio` and `prometheus` speak 1 and 5, and choose 5 when errata offers it, so an older
errata still runs them. `alertmanager` reads Alertmanager's configuration, which is no Kubernetes
object, and stays on 1.

## The objects reach the plugin as files

errata sends the objects in the extract request's `files`, one file for each file an object came
from, under that file's path, such as `mesh/templates/vs.yaml` or a kustomization's
`base/rules.yaml`. Each object is JSON on one line after a `---` line, as the `applied` kind already
sends a render's objects to a predict ([ADR 0026](0026-a-predict-is-sent-the-objects-an-apply-sends-and-never-renders.md)).

- **The plugin reads them as it reads manifests.** A YAML reader reads JSON, so `istio` and
  `prometheus` read a render with no change of their reading code, with the same refusals and the
  same bounds. A new message would need a second reader in each plugin.
- **A value's place is a place of the repository.** The path is the template or the resource the
  object came from, which a report names and SARIF places, as a `rendered` value is placed. A
  synthetic path, such as `rendered/0.yaml`, would place a finding nowhere a user can open.
- **The line is 0.** A rendered line is no line of the template: Helm's output and the committed
  text do not line up, and a value a values file sets is written by the template, not by the
  values file. So errata places each value, and each node of its data, at its file's line 0, as the
  `rendered` kind does. Tracing a value through the chart's templates to the values file that set
  it would need Helm to report where each value came from, which it does not.

The request holds no member that says the files were rendered. The plugin needs none: it reads
objects either way, and errata, not the plugin, places the values.

## What is literal in a rendered object

A value a chart computes from its values files is a fact of the render: the reconciler applies
that value, so it is literal, as a `rendered` value is. A value is not literal when the plugin
marks it, when the provider marked its object as one it cannot vouch for (a template that wrote a
random value, the clock or a cluster's version), and, where Flux substitutes, when its text, or a
scalar or a key of its data, holds a variable Flux replaces after the render. errata adds the last two marks itself, from the render,
by the object on the value's line (object *i* of a file is on line 2*i*+2). A value on no object's
line is judged by every object of its file. The plugin's description may say no value is not
literal, so errata describes the entry as one whose values may be, and adds `, rendered` to its
label.

## Bounds, failures and the network

The render is a render request, with its 60 s bound, the environment of protocol 1 and the
Kubernetes plugin's guards that keep it offline
([ADR 0024](0024-the-kubernetes-plugin-stays-offline-by-guards.md)); the extract that follows has
its own 30 s. The rendered files are held to the entry's `max_bytes` together, as every extract
request's files are, and a render whose objects hold more makes the rule unknown. A render that
fails, one that needs the network, a provider that does not render and one that is not installed
make the rule unknown, never true or false. Globs that match no file render nothing, a render may
return no object, and in both the plugin is not started, so `allow_empty` decides.

An entry whose description declares searches
([ADR 0030](0030-a-plugin-names-the-files-its-tool-searches-and-errata-sends-them.md)) may not name
a render: its searches find a tool's files in the repository, and the plugin is sent the render's
objects instead. No plugin that searches reads Kubernetes objects today.

## Considered options

- **Synthetic paths**, one file for each object, such as `render/<kind>/<name>.yaml`. A finding
  would name a path the repository does not hold. Not chosen.
- **A new message or member**, such as `objects` beside `files` in the extract request. Each plugin
  would need a second reader for it, and errata would need its checks of a value's file and line
  twice. Not chosen.
- **The plugin renders itself**, sent the chart's sources. Every manifest plugin would carry Helm
  and Kustomize, the weight ADR 0024 keeps in the Kubernetes plugin. Not chosen.
- **One render for all the entries that read it**, cached by its sources and settings. A run reads
  each entry for the repository and each witness, whose files differ, so the key would be the
  sources' bytes as well as the settings, and the cache would hold every render's objects at once.
  The `rendered` and `applied` kinds render once for each extract, and so does this. A render of a
  chart takes about as long as the plugin's own start; a cache can come later, behind the same
  entry, if a repository shows the cost. Not chosen now.
- **`dir` and `provider` at the top of the entry**, as `rendered` writes them. They would take two
  names from every plugin, `dir` among them, which python-tool declares. Not chosen.

## Consequences

errata speaks protocols 1 to 5; dropping one is a breaking change. An entry that names a render
costs a render request before each extract request. `istio` and `prometheus` releases that speak 5
need an errata that speaks 5 to read a render; under an older errata they speak 1, and an entry
with `render` does not load there. A value read from a render sits at line 0 of the template or
resource its object came from, so a message cannot point at the line of the values file that set
it.
