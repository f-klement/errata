# An apply the server refuses is an erratum

[ADR 0026](0026-a-predict-is-sent-the-objects-an-apply-sends-and-never-renders.md) sends each object
of an applied entry to the API server as a server-side apply dry run. The dry run passes the object
through the same validation and admission an apply meets, so the server refuses on the dry run much
of what it would refuse on the reconciler's apply: a change to a field it holds immutable (a `Job`'s
`spec.template`, a `Deployment`'s `spec.selector`), a field validation refuses, an admission
webhook's denial, Pod Security's. ADR 0026 made every such refusal an error, which makes the rule
unknown. An unknown fails the run, but it says that errata could not tell, and for some refusals errata can: the
reconciler's sync will fail, and keep failing on every retry, until the repository changes. This
record says how such a refusal becomes an erratum, and which refusals errata takes.

The rule this record holds to is the one errata holds every verdict to: a wrong value is never
acceptable, and an unknown always is. errata reports a refusal as false only where it can vouch
that the reconciler's apply cannot succeed. Where it cannot, the refusal is an error and the rule
is unknown.

## A predict's reply can be a refusal

Protocol 2's reply to a predict holds exactly one of `files`, `error`, `gap` and, new here,
`refused`: a list of the objects the live system says it would refuse to apply. Each entry names
the object's file, its place there, its `api_version`, `kind`, `namespace` and `name`, and the
system's `message`. A render or a read reply that holds `refused` breaks the protocol, and errata
refuses it, as it refuses an empty list and an entry that names a file the predict was not sent.
Protocol 2 has shipped in no release yet (v0.5.1 speaks protocol 1 alone), so the member joins
version 2 rather than opening a version 3.

The plugin host returns the refusal as a `*provider.Refused`. The applied kind matches each refused
object against the entry's object selector, as the `k8s` reader selects objects in a file:

- When the entry selects a refused object, the kind returns a `*check.Refused` that names the
  refused objects it selects, and `rule.Run` makes the rule false with that message, whatever the
  rule's other extractors returned. The system will not hold what the rule reads there. The
  extractors stop at the refusal, as they stop at a gap.
- When the entry selects none of them, the kind returns an error, and the rule is unknown. Whether
  the objects it does select are applied beside a refused one is the reconciler's to decide: Flux
  applies none of a set it cannot apply whole, and Argo CD applies the rest of a sync wave. errata
  does not know which reconciler applies the entry.

The Kubernetes plugin applies every object of the request in turn, and an object the server
refuses does not stop the others, so the refusal names each refused object. An error or a gap
after a refusal leaves the refusal the reply. A rule over an object errata could not tell of then
selects no refused object and is unknown.

## Which refusals are the apply's

A refusal is the apply's only when another apply of the same objects meets it again. The dry run
checks each object against the cluster as it is before the apply. The real apply changes the
cluster object by object, the reconciler retries what failed, and a push can change other entries
that a reconciler applies first (a CRD in its own Flux Kustomization or Argo CD sync wave, a
Namespace's Pod Security label in an infrastructure entry, a Kyverno policy in a policies entry).
So a refusal that rests on anything but the object itself and the live copy of it may not stand,
and errata must not report it as false.

The owner decided on 2026-11-30, in two steps: errata takes **kube-apiserver's own refusal of a
change to an immutable field of a kind it serves as one of its own**, and nothing else. The first
step took all of kube-apiserver's field validation of its own kinds. The verify pass after it found
that a built-in mutation runs before that validation and reads other objects: `LimitRanger` copies
a LimitRange's default limits into each container of a Pod it creates, so a Pod that requests
`500m` with no limit, under a default limit of `200m`, is refused as invalid, and a push that raises
the default in an infrastructure entry makes the real create succeed. A check of a value, or of one
field against another, can read what such a mutation wrote. An immutable field's check compares the
object with its live copy, whatever a mutation writes elsewhere, so the second step ("Immutable
fields only") keeps that alone. The plugin tells it apart by four things together:

- The kind. The plugin already reads the `APIService` of each group and version before the first
  patch, to refuse a kind an aggregated API server serves. kube-apiserver labels the `APIService`
  of each of its own groups `kube-aggregator.kubernetes.io/automanaged: onstart` as it starts, and
  that of a CustomResourceDefinition's group `kube-aggregator.kubernetes.io/automanaged: "true"`.
  A refusal is taken only for a kind under an `onstart` `APIService`. A custom resource's schema is
  its CRD's, which another apply may change, and an `APIService` with neither label is one errata
  cannot vouch for. The label belongs to a group and version, not to a resource, and no custom
  resource is served under an `onstart` one. Measured on kube-apiserver v1.37.0: a CRD approved
  (`api-approved.kubernetes.io`) into `networking.k8s.io/v1` becomes Established, but its objects'
  path answers 404 and discovery of `networking.k8s.io/v1` does not list it, since kube-apiserver's
  own handler for that group and version answers first. A CRD in a new version of a built-in group
  (`v9` of `networking.k8s.io`) gets an `APIService` of its own, `v9.networking.k8s.io`, labelled
  `"true"`.
- The Status. Reason `Invalid`, details that name the object, and causes that are each an immutable
  field's. `field.Error` writes a cause's message as its type, its value for an `Invalid`, and its
  detail. So a cause counts when it is a `FieldValueInvalid` whose message ends `: field is
  immutable` (`ValidateImmutableField`, which a `Job`'s `spec.template` and a `Deployment`'s
  `spec.selector` meet), or a `FieldValueForbidden`, which prints no value, whose message starts
  `Forbidden: field is immutable` (an immutable `ConfigMap`'s or `Secret`'s data). The words are
  read at the end of an `Invalid`'s message and at the start of a `Forbidden`'s, so a value that
  quotes them counts for nothing. One cause of any other kind beside them makes the refusal an
  error. kube-apiserver v1.36 and older refuse a change to a StatefulSet's spec as one `Forbidden`
  in other words (`updates to statefulset spec for fields other than ...`), so that refusal is an
  error too, an unknown where a false would be right. v1.37 refuses each field instead, its
  `serviceName`, `podManagementPolicy`, `volumeClaimTemplates` and `selector` among them, with
  `: field is immutable`, and that refusal is taken.
- The message. `NewInvalid` writes `<kind>.<group> "<name>" is invalid: ` for the object
  (`Job.batch "migrate" is invalid: `, `ConfigMap "settings" is invalid: ` for the core group),
  and the plugin reads it from its start. The webhook dispatcher passes a webhook's own reason,
  code and details through, so a webhook can answer with reason `Invalid` and causes of its own
  choosing; but it puts `admission webhook "<name>" denied the request` before the webhook's
  message, so no webhook denial has validation's message. A ValidatingAdmissionPolicy's denial
  starts `ValidatingAdmissionPolicy '<name>'` and its causes carry no field error type.
- The live copy. An immutable field's refusal rests on the live copy, so the plugin reads it with a
  GET, which the dry-run guard lets through, and the refusal is an error when that copy will not
  meet the reconciler's apply as it met the dry run. A live copy that shows a client-side apply
  ([ADR 0026](0026-a-predict-is-sent-the-objects-an-apply-sends-and-never-renders.md)'s guard: the
  `last-applied-configuration` annotation, or an `Update` entry of the field manager) is applied by
  a three-way merge, which deletes a field the dry run's server-side apply keeps, and that field may
  be what the server refused. A live copy with a `deletionTimestamp`, waiting on its finalizers,
  and one with `spec.ttlSecondsAfterFinished`, a Job the TTL controller deletes once it finishes,
  are gone when the reconciler retries, and the retry creates the object. A GET that fails is an
  error as well.

An allocator's refusal of a Service's port or IP is not taken: the apply may move it from another
Service of the push or prune that Service, and the retry then succeeds. The Status condition leaves
it out with no reading of its own, since the registry returns the allocator's error alone, before
validation's, and its one cause carries the allocator's words ("provided port is already
allocated", "failed to allocate IP"), never an immutable field's.

Every other failure is an error, so the rule is unknown:

- An admission webhook's denial at any code, Kyverno's and Gatekeeper's among them. errata cannot
  read what a webhook decides on: a policy another entry changes, other objects the cluster holds
  (Gatekeeper's `K8sUniqueIngressHost`), the webhook server's own version.
- Pod Security's refusal, since the namespace's label sets it and another entry may change that.
- A ValidatingAdmissionPolicy's denial. Its dispatcher also writes a policy's compile error, a CEL
  runtime error and a cost budget run out as a denial, and the policy is an object another entry
  may change.
- A custom resource's validation, for its CRD.
- Any validation refusal of a built-in kind that is not an immutable field's: a value out of range,
  a required field left out, one field checked against another. A mutation before it, built in
  (`LimitRanger`) or not, may have written what it checks.
- An exceeded quota, a LimitRange's refusal, a quota whose usage is not known yet, a namespace
  being terminated or not found, and an admission plugin not ready.
- A Status client-go made up for a reply that held none (the cause `UnexpectedServerResponse`):
  the server did not say why.
- A timeout, too many requests, a conflict, an internal error, and a webhook that does not support
  dry run (`BadRequest`) or could not be called.

The authorizer's refusal of the apply stays the gap of ADR 0026.

One edge remains. A mutating webhook or a MutatingAdmissionPolicy runs before validation and can
change the object. A change the repository makes to an immutable field is refused whatever a
mutation writes elsewhere in the object, unless a mutation writes that very field back to the live
value, which errata does not guard against. The ticket's own example stays false: a change to a
`Job`'s `spec.template` is refused as immutable whatever a mutating webhook writes into it.

### An object the reconciler recreates

A reconciler can be told to delete and recreate an object it cannot apply, which is what an
immutable field calls for: Flux's `spec.force` on the Kustomization or the object's annotation
`kustomize.toolkit.fluxcd.io/force: enabled`, Argo CD's `Replace=true` or `Force=true` sync option
on the Application or in the object's `argocd.argoproj.io/sync-options`, and `helm --force`. A
delete and a create are other requests than the apply, which the server may let through. So a
refusal of an object that carries either annotation is an error.

A hook is recreated too. Helm renders its hooks with the rest of a chart, and plain YAML holds Argo
CD's. An object annotated `helm.sh/hook` or `argocd.argoproj.io/hook`, with any value, is run as a
hook, not applied: both delete the last run's object and create a new one by default (Helm's
`before-hook-creation`, Argo CD's `BeforeHookCreation`). A database migration Job run as a
`pre-upgrade` or `PreSync` hook, whose image changes on every release, meets the finished Job of the
last release, and the dry run refuses its `spec.template`; the sync succeeds. So a refusal of a hook
is an error. The Kustomization's and the
Application's settings are not in the request, so the entry's predict takes a `force` setting:
`force: true` says the reconciler recreates objects, and makes every refusal of the entry an error.
Without any of them, a refusal of an immutable field is false.

## Considered options

- **Keep every refusal an error.** The rule is unknown, the run fails, and the message is the
  server's. The output then says errata could not tell, of the cases where it can, and a suite
  that tolerates an unknown, as a team waiting on a cluster may, passes a sync that will never
  succeed. Not chosen.
- **The refusal as an error the core reads by its words.** No protocol member, and errata's core
  would read a provider's prose for a verdict, which a second provider would word otherwise. Not
  chosen.
- **Admission's denials too**, a webhook's at a code a denial is given at, and Pod Security's,
  with every refusal of a push made an error when the push also holds an object that changes
  admission (a CRD, a Namespace, a quota, a webhook configuration, a Kyverno or Gatekeeper
  policy). The verify pass of the first review round found that no list closes it: another engine's
  policies (Kubewarden, OPA rules loaded from ConfigMaps), a webhook that denies on other objects
  the cluster holds, a webhook server upgraded in the push, and the same objects changed by
  another entry of the push all give a wrong false. Not chosen (the owner, 2026-11-30).
- **Every 403 but the authorizer's is the apply's**, as ADR 0026 read them. kube-apiserver refuses
  with a 403 for reasons of its own state too: a quota whose usage is not known yet, an admission
  plugin not ready, a namespace being terminated. An erratum on those would be wrong. Not chosen.
- **A refusal makes every rule over the entry false.** Under Flux that is right, since Flux applies
  none of the set. Under Argo CD the objects the server accepts are applied, and a rule over one of
  them holds. Not chosen: the refusal names its objects, and a rule that selects none of them is
  unknown.
- **A built-in check of its own**, apart from the rule that asked. One refusal would be one erratum
  rather than one for each rule over the object, and it would need a check no config writes and an
  entry that is no rule's. The rule that asked is the claim the refusal falsifies. Not chosen.

## Consequences

An applied rule has three outcomes beyond its verdict on the values: skipped with the gap, unknown
with an error, and false with a refusal of an object it selects. A provider other than Kubernetes
replies `refused` only for what its live system says it would refuse on every apply, and names each
object. A user whose reconciler recreates objects sets `force: true` under the entry's predict.
Every admission denial, a webhook's, Pod Security's and a policy's, every custom resource's
validation, and every built-in validation refusal that is not an immutable field's stays unknown: errata reports them as the server wrote them, and the rule fails the
run as unknown rather than false.
