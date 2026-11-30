# The Kubernetes plugin reads a cluster through a package render cannot link

[ADR 0023](0023-a-provider-is-a-plugin-that-speaks-protocol-2.md) gave protocol 2 its read request,
the variables a provider names for it, and the gap a read replies with when the live system cannot
be reached. [ADR 0024](0024-the-kubernetes-plugin-stays-offline-by-guards.md) kept the render of
`errata-ext-kubernetes` offline by guards, by its own import rule and by a test that runs it in a
network namespace with no network. Read is the first request that goes to a cluster, so the plugin
now holds code that must reach the network beside code that must not. This record says how the two
live in one binary, what read sends and replies, and what a rule over live objects means. The owner's
decisions of 2026-11-27 (ADR 0023 and 0024) and D4 of #138, rules over live objects come with this
ticket, frame it; no choice here falls outside them.

## Read is a package of its own, which the command hands to the render package

`internal/ext/kubernetes/cluster` is the plugin's one path to a cluster. It loads the kubeconfig
with client-go's default loading rules, builds a dynamic client, and maps a kind to its resource with
a RESTMapper built from the cluster's own discovery, so a custom resource reads as a built in kind
does and the plugin has no code for any kind. It also answers the read request.

The render package, `internal/ext/kubernetes`, does not import it. `kubernetes.Main` takes an
`Online`, the operations that reach a cluster and the variables they need, and the command,
`cmd/errata-ext-kubernetes`, passes `cluster`'s. `Respond` sends a read request to `Online.Read`; a
render request goes to `renderReply`, which is not handed `Online` at all. Three things hold the
split:

- depguard's `kubernetes-renders` still names every import of the render package, and `cluster` is
  not among them. `cluster` has a rule of its own, `kubernetes-reads`, a strict allow list of the
  standard packages and the client-go and apimachinery packages it imports.
- `TestTheRenderLinksNoReadPath` in `cmd/errata-ext-kubernetes` lists, on every platform errata
  ships for, what the render package links, and fails when it links `cluster`, client-go's
  kubeconfig loader (`tools/clientcmd`) or its discovery mapper (`restmapper`). Helm already links
  client-go's REST and dynamic clients for `lookup`, which the render refuses (ADR 0024), so the
  test names the packages that only read adds. It also fails when the read path stops linking one
  of them, so the list cannot go stale and pass on nothing.
- `TestTheRenderNeedsNoNetwork` still renders a chart and an overlay in a namespace with no network,
  now with the binary that holds the read path.

Render still calls `Offline`, which empties `PATH` and points the HTTP proxy at a closed port. errata
starts the plugin once for each request, so that never touches a read.

`TestNoLinkedPackageReachesBeyondTheList` holds what the binary links, and the read path adds rows
to `testdata/beyond-offline.txt`: the kubeconfig loader opens files and the client-go transport uses
the network. A person reads each row before it is added, as ADR 0024 asks.

## What read reaches, and with what

The plugin names these variables in its describe reply, and errata passes them, with its own values,
to read alone: `KUBECONFIG`; `HOME`, and on Windows `USERPROFILE`, `HOMEDRIVE` and `HOMEPATH`, where
client-go finds `.kube/config`; and `KUBERNETES_SERVICE_HOST` and `KUBERNETES_SERVICE_PORT`, which
tell client-go to use a pod's service account. These are what client-go's loading rules read. None
is a variable errata refuses a plugin. An exec credential plugin that the kubeconfig names runs with
the environment the plugin got, so one that needs another variable, or a command found on `PATH`,
fails; the read is then unknown, with client-go's message.

Every request passes a guard before it leaves the process. The read's guard, `cluster.ReadOnly`,
lets GET alone through, so discovery, a get and a list reach the cluster and a write does not,
whatever the code above it asks for. A GET that upgrades the connection, whose query holds a
`watch` or `follow` key, or whose path holds a `proxy`, `exec`, `attach`, `portforward`, `log` or
`watch` segment, is refused too, since it opens a stream or reaches past the objects of a resource
into a pod or a backend. A provider reads and predicts and never applies (ADR 0023);
this makes that a test rather than a promise. Each request has a timeout of 20 s, and the whole
read, discovery included, has a deadline of 50 s, below errata's 60 s bound on a provider request,
so the plugin still answers with what went wrong before errata kills it.

## The read request and its reply

The read spec selects objects as the `k8s` reader's `object` does: `kind`, required, and
`apiVersion`, `namespace` and `name`, each optional. With no `apiVersion` the kind is looked up in
every group the cluster serves, and a kind two groups serve is refused, naming them. So is any kind
while some group's discovery has failed, such as an aggregated API that is down: that group could
serve the kind, and reading the group that answered would give a value of another object. The
message names the failed groups and asks for `apiVersion`. With a name the
plugin gets one object; without, it lists them, in one namespace or in every namespace, in pages of
500. A namespace given for a cluster scoped kind is refused.

The reply holds one file for each object, `<apiVersion>/<kind>/<namespace>/<name>.json`, or
`<apiVersion>/<kind>/<name>.json` for a cluster scoped one, holding the object as JSON as the server
returned it, with `metadata.managedFields` left out: that is the server's bookkeeping of who set each
field, often larger than the object, and no rule reads it. An object that does not exist, or a list
with no item, is a reply with no file. The plugin stops at the request's `max_bytes` and at 100000
files and replies with an error then, as the protocol asks.

A read replies with a gap when the cluster cannot be reached at all: no kubeconfig names a cluster
and no service account is mounted; the server does not answer, a refused connection or a name that
does not resolve; or the server refuses the credentials (401) or the read (403). Each is a missing
system or a missing grant, not a fault errata could report on, so the check is skipped by name, as a
check whose provider is not installed is. Any other failure, a kubeconfig that does not parse, a kind
the cluster does not serve, a request that times out, a 500, is the reply's error, and the check is
unknown.

The protocol needs nothing new for this: protocol 2 already carries read's spec, files and gap.

## The live kind

`live:` is an extractor kind of errata's, in `internal/live`, beside `rendered:`:

```yaml
- id: replicas-match
  reason: production runs as many replicas as the chart sets
  scope: live
  provider: kubernetes
  extract:
    running: {live: {provider: kubernetes, object: {kind: Deployment, namespace: prod, name: api}, path: spec.replicas}}
    chart: {rendered: {provider: kubernetes, dir: deploy/web, files: ["deploy/web/**"], object: {kind: Deployment, name: api}, path: spec.replicas}}
  agree: [running, chart]
```

It sends the provider a read request for its object and reads its path in the objects returned with
the `k8s` reader, as `rendered:` does with a render's: by object, container, port and volume. A
value is at the reply's path for its object, line 0, marked as a place where no file is, so SARIF
puts the result at the check and no report points into the repository at a file that is not there.

A rule that holds a `live:` entry has scope `live` and names the same provider, and a rule of scope
`live` holds at least one: otherwise it would be true of the running system without reading it. A
repo rule may not hold one, since a repo check reads only files. Other entries of a live rule read
the repository as before, so a rule compares the cluster with the chart that should describe it.

### When the read cannot answer

A gap in the read's reply makes the extractor fail with `check.Unreached`, and the rule is skipped
with that gap, whatever its other extractors returned. So no cluster, and no permission to read it,
is a gap for a live check, as ADR 0023's skip of an uninstalled provider is. errata cannot ask
before the run which entries can reach their system, so the gap is found when the entry runs.

A selector that matches no live object makes the rule unknown, whatever `allow_empty` says: the
check names an object the running system should hold, and the claim was not tested. A file glob
that matches nothing is different, a repository that holds none of a kind of file; a cluster that
holds no object the check names is a failure of the claim's premise, and `allow_empty` does not
excuse it.

### What literal means for a live value

A live value is what the API server holds, which is the object as it was last written and
defaulted, not as a file wrote it and not as a process sees it. It is literal when the server holds
the text itself: `spec.replicas` is the number the server holds. The kubelet still expands
`$(NAME)` in a container's command, args and env values when it starts the container, and the server
holds the reference, so the `k8s` reader's marks still apply: such a value is not literal, and a
rule compares it only with `skip_not_literal` leaving it out. No template marks apply, since no
template made the object.

## Testing

The tests reach a fake API server on the loopback, `internal/ext/kubernetes/cluster/clustertest`,
which serves discovery for the resources a test gives it and gets and lists their objects, in pages
when asked. It answers discovery aggregated (`apidiscovery.k8s.io/v2`) when client-go asks for it,
as API servers since 1.30 do, and with the legacy documents for a test that asks it to, as older
ones do; a test can fail one group version's discovery, which aggregated discovery marks stale.
client-go's fake dynamic client skips the kubeconfig, the transport and discovery, which are the
parts that decide a gap, and envtest downloads an API server and etcd at test time, which the test
runner does not allow. The fake server runs the plugin's real path: the kubeconfig names it,
client-go discovers it, and the guard holds every request to it.

## Considered options

- **A second plugin for read**, `errata-ext-kubernetes-live`, so the render binary links no read
  code. A provider is a plugin's name (ADR 0023), so a check would name two providers for one
  cluster, and a rule comparing a render with a read could not name one. Not chosen.
- **A build tag** that leaves the read path out of a render build. errata runs one build of a
  plugin at its pinned checksum (ADR 0021), so both operations must be in that build. Not chosen.
- **The render package dispatching to the read package itself.** The render package would then link
  the kubeconfig loader, and the import rule could hold the split only by convention. Not chosen.
- **A selector that matches nothing is a gap**, as no cluster is. The cluster was reached and
  answered; the object the claim needs is not there, which is the claim failing to apply, not a
  missing system. Not chosen.

## Consequences

The plugin's describe reply names read and seven variables, so `errata plugin install kubernetes`
records them in `errata.lock` at the next release, and a lock that pins the plugin without them
refuses that build until it is installed again. A live rule can fail a run on what a cluster holds,
with `--fail-on-skip` failing it too where no cluster is configured. A Helm or client-go upgrade
that adds to what the render package links still fails `TestTheRenderLinksNoReadPath` only for the
packages it names; the rows of `beyond-offline.txt` hold the rest.
