# kustomize reads the ids of the objects an entry must match

The `kustomize` extractor works out the value `kustomize build` gives a field from the
kustomization files alone. Some entries of a kustomization file make the build fail when no
object of the build matches them: a strategic merge patch with no target, a ConfigMap or Secret
generator with `behavior: merge` or `replace`, and a `replicas` entry. A reader of kustomization
files alone cannot tell whether such an entry matches, so until this record it either marked every
value not literal or left the entry unchecked and returned a literal value for a build that
fails. Status: accepted. The owner settled it during the v0.6.0 wave.

## Decision

errata reads the manifests the tree names for each object's group, version, kind, name and
namespace, and nothing else of them. It follows those ids through the build as kustomize api
v0.21.3 does: the namespace, prefix and suffix transformers change them and keep the ids an object
had before, and a generator adds the object it makes. Each entry is then matched by kustomize's
own rules, `ResId.Equals` over every id an object has had, with a cluster scoped kind in no
namespace. errata refuses the tree where kustomize refuses it:

- a patch with no target, inline, by path or under `patchesStrategicMerge`, whose object no id of
  the build is, or is twice;
- a generator entry that merges or replaces and finds nothing of its name to merge with, or that
  creates what the build holds already;
- a `replicas` entry whose name no Deployment, ReplicationController, ReplicaSet or StatefulSet
  has had;
- two objects with one id as they stand, which kustomize refuses when it adds the second or when
  a `namespace` gives them one id.

`replicas` therefore no longer makes every value not literal. `vars` and `replacements` still do:
errata reads neither inside.

Where errata cannot know every id, it vouches for nothing the entry decides, and every value is
not literal. That holds for a remote resource, a URL, a manifest over `max_bytes` or the file
limit, a document whose kind or name it cannot read, a generator plugin, a Helm chart, a generator
entry whose name, namespace or behavior errata cannot read, a patch that may rename what it patches (one with
options, a `$patch` directive, or a JSON patch), a patch or manifest that writes one of kustomize's
`internal.config.kubernetes.io/` annotations, by which kustomize renames an object or matches it
by an old id, and a tree with `crds`, `configurations`
or `openapi`, which may scope a kind otherwise than kustomize's builtin schema does. A JSON
patch counts only when an operation of it touches the object's `kind`, `apiVersion`,
`metadata`, or its `name`, `namespace` or `annotations`.

Two objects of one id need no entry to fail the build: kustomize refuses the second when it adds
it, or when a `namespace` gives the two one id. errata refuses them where it knows both ids.
Beside an object it cannot identify, a duplicate may hide, so the owner decided on 2026-11-30 to
close that gap: no value the build writes into objects is literal when the build
holds the objects of a remote resource or component, a Helm chart, a generator or transformer
plugin, or a manifest errata cannot read, or, where it holds two objects or more, an object a
step errata does not read may have renamed. Under `openapi`, two objects that differ in their
namespace alone count too, since the schema may make their kind cluster scoped. This is the
narrowest rule that is sound. A `namespace`, `namePrefix` or `nameSuffix` errata reads keeps the
ids it knows known, so it does not count on its own, and a build of one known object cannot hold
a duplicate. The cost is that every overlay of a remote base and every tree with a Helm chart
reads no literal image, namespace, prefix or generator key: a wrong value is never acceptable,
and a value that is not literal always is.

A Helm chart's version is the kustomization file's own text, which no step of the build
changes, so the owner decided on 2026-12-01 to exempt it: no object errata cannot identify, no
entry it cannot match, no `vars` or `replacements` entry and no patch marks it. It stays not
literal for what it means (no `repo`, a range, a template file). A file the kustomization names
that kustomize cannot decode, a `replacements` file as much as a `configurations` or `valuesFile`
one, leaves it literal, and a kustomization file kustomize cannot decode is refused.

A patch fails the build when it does not apply to its object: a JSON patch operation on a path
the object does not hold, a `test` that fails, an operation kustomize cannot read, and a strategic
merge patch that holds a field in another kind than the object does, or than a later step reads
it as. errata reads ids, not fields, so it cannot show that any patch applies, and the owner chose
to close this gap too. The rule is the coarse sound one: a JSON patch with an operation, and a
strategic merge patch that states more than its object's apiVersion, kind, name and namespace,
make no value the build writes literal, with a target or none. Every `patchesJson6902` entry
counts, since kustomize refuses even an empty one there. A finer rule would read each object's
fields through every step before the patch, which errata does not model; a patch whose target
matches nothing builds, and errata counts it anyway, since it does not resolve targets.

errata also refuses a path the tree names that names no file: a patch's path, a
`patchesStrategicMerge` entry, a generator's `files`, `envs` and `env`, and a `generators`,
`transformers` or `validators` entry. It checks them as it checks a resource, with the same
existence and load restrictor rules.

## Considered options

- **Mark every such entry's tree not literal.** This is safe, but a target-less patch and a
  generator merge are the common forms of an overlay, so most real overlays would give nothing
  literal.
- **Vouch only for the kustomization files.** The reference would say that errata does not check
  whether an entry matches a manifest. This keeps the extractor free of manifests, but a literal
  value would then come back for a build that fails, which errata's rules never allow.
- **Read the ids of the manifests.** This is the chosen option. It reads a small, fixed part of
  each manifest: the fields kustomize itself matches by.
- **Read literal beside objects errata cannot see.** Before 2026-11-30 errata refused a duplicate
  only among ids it knew, and a remote base's overlay kept its literal values. A duplicate inside
  or beside the remote's objects then read literal for a build kustomize refuses. The owner
  rejected it.

## Consequences

The extractor now reads manifest files, bounded by limits of their own: `max_bytes` and the file
count, kept apart from the kustomization files' budget so a large manifest cannot push the
kustomization files over theirs. A manifest past those limits is not read, and its objects leave
the match unsure rather than refusing the tree. Matching an object is a step of the read's step
budget, as running a transformer over it is. The values the build renders into the objects stay
with the Kubernetes provider's render operation, as before.
