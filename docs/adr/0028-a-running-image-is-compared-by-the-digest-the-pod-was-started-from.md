# A running image is compared by the digest the pod was started from

Use case 7 of the v0.6 line asks for a report of each container whose running image is not the
image git pins. [ADR 0025](0025-the-kubernetes-plugin-reads-a-cluster-through-a-package-render-cannot-link.md)
gave errata the `live` kind, which reads objects through a provider. This record says how a `live`
entry finds a pod's pin in the manifests, which digest of a pod counts as the one it runs, and when
errata refuses to compare rather than report.

## The entry

A `live` entry with `pinned` names the manifests that pin the images, in place of `path`:

```yaml
running: {live: {provider: kubernetes, object: {kind: Pod, namespace: prod}, pinned: {files: ["deploy/**/*.yaml"]}}}
```

It returns one value for each container whose spec names another digest than its pin, as the
runtime confirms, or whose pin names no digest, at the pin's file and line, with the pin's text as the value's. The value's origin
names the pod, the container and both digests. A rule `allow_empty: [running]`, `assert:
size(running) == 0` reports them, as the fields git cannot remove are reported. No new erratum
kind, rule form or protocol member is needed: the plugin's read already returns pods and their
owners as the server holds them.

The manifests are read by the `k8s` reader's parse and marks (`k8s.Pins`): every container,
init container and ephemeral container of every workload object, with the object's apiVersion,
kind, namespace and name. A template file's computed image is not literal, as the `k8s` kind
says. The image kind's own reader (#93) returns the same images but names the object in an origin
string; the join needs the parts, so `Pins` returns them as fields.

## Which object pins a pod

A pod's pin is in the nearest object above it that the manifests hold: the pod itself, its
controller (by the owner reference with `controller: true`), or, when that controller is a
ReplicaSet of `apps` or a Job of `batch`, the controller of that. So a Deployment pins the pods of
its ReplicaSets, a CronJob the pods of its Jobs, and an Argo Rollout the pods of its ReplicaSets.
errata reads the ReplicaSets and Jobs, in the pods' namespace, only when a pod needs them, and
matches the owner by name and uid, so a ReplicaSet recreated under the same name is not the pod's.
A manifest object matches by API group, kind, namespace and name. One that writes no namespace, or
a null one, pins no pod: kubectl's context namespace, a kustomization's `namespace:` and an Argo
destination each decide it outside the file, so matching it as `default` would compare a pod with a
pin that may not be its own, and passing its pods over would pass pods errata never compared. A pod
whose owner chain reaches that group, kind and name makes the rule unknown in every namespace,
`default` included, naming the manifest and the pod; writing the namespace in the manifest makes
the pin count. A template file that computes an object's namespace or name is refused, since the
rendered names are not the file's, and so is an object with a pin, in any file, whose namespace or
name the API server would not take, or that writes no name, as with `generateName`: a Helm chart's
templates are plain `.yaml`, and no pod's owner carries the template's text or an empty name. Init containers match the pin's init containers and containers
its containers. A container no object pins, such as a sidecar an admission webhook injects, is
passed over, and so is an ephemeral container, which no template may hold, a container that has not
started, and a pod that succeeded or failed. Two pins of one container, from two manifests of one
object, make the rule unknown, naming both.

A selector none of whose pods any manifest pins makes the rule unknown: a glob that names the wrong
directory, or manifests of another namespace, would otherwise pass on nothing. The manifests are
read as the files write them, not as kustomize or Helm render them.

## Which digest a pod runs

A container status carries an image ID, and its forms differ by runtime: containerd writes
`docker.io/library/nginx@sha256:...`, the docker shim `docker-pullable://nginx@sha256:...`, and an
image with no repository digest, such as one imported from a tarball, has only its own ID,
`sha256:...` or `docker://sha256:...`. Where the ID names a repository, its digest is one of the
digests the runtime holds the image under. That is not always the digest the pod was started
from: a runtime pulls an index by its digest and may hold the image under the platform manifest's
digest as well, and report either. git usually pins the index. So a digest of the image ID that
differs from the pin is no evidence of another image.

errata compares as follows, with G the pinned digest:

1. The image ID's digest is G: the runtime holds the running image under G. They agree.
2. The pod's spec names a digest D for the container, and the runtime confirms the container was
   started from it: the image ID's digest is D, or the status's image names D. The spec alone is
   not enough, since a pod's image can be changed and the container not yet restarted. D equal to G
   agrees; D another digest is a value, "whose spec names D where git pins G, as the runtime
   confirms; D may be another image, or one platform's manifest of the index G".
3. Anything else is refused, and the rule is unknown: the spec names a tag, or a digest the runtime
   does not confirm, and the image ID's digest is not G. It may be a platform's manifest of G's
   index, and only the registry could say.

So errata refuses where the cluster cannot say, and resolves nothing through a registry: a
provider reads the cluster alone, and asking a registry would be a second system with its own
credentials and gaps. Case 2 compares digests as the references write them: a cluster whose
object names a platform's digest where git names the index is reported, since the object in the
cluster then names another digest than git writes. Without a registry errata cannot tell a
confirmed D from a platform manifest of G, so the value claims only that the spec names D where
git pins G, and says D may be G's platform manifest; it does not claim the container runs another
image. Refusing case 2 instead would leave no case in which the entry reports a digest at all.

## The pin

The pin is read with `internal/imageref` (#93), the one parser of image references. A pin that
names no digest, such as `nginx:1.27`, is a value, unpinned, and is not compared: a tag names no
fixed image. A pin errata cannot vouch for is a value not literal, so `skip_not_literal` leaves it
out and the rule is unknown otherwise: one a template file computes, and one that is no reference
`imageref` reads, such as `${REGISTRY}/api`.

## Considered options

- **Compare the image ID's digest with the pin, and report every difference.** A runtime may report
  a platform manifest's digest for an image pulled by its index, so a pod that runs exactly what git
  pins would be reported. Not chosen.
- **Resolve an index through the registry.** It answers case 3, but needs network access and
  credentials errata's providers do not have, and a registry that is down would turn a check of the
  cluster into a check of the registry. Not chosen; the refusal's message says to name the digest
  in the pod's image, or, where the spec names it already, that the runtime does not confirm it.
- **A rule that joins an `image` entry with a `live` entry.** The rule language has no join by
  owner, and the join needs the owner chain read from the cluster. Not chosen.
- **The plugin compares.** The pins are in the repository, which a read request does not carry,
  and core already holds both sides. Not chosen.

## Consequences

`internal/live` imports `internal/imageref`. A `pinned` entry starts the plugin once for the pods
and once for each owner kind it needs, at most three reads, each bounded by the entry's
`max_bytes`. A cluster whose runtime reports neither the spec's digest nor the pin in a pod's
status makes the rule unknown for that pod until its spec names the pinned digest.
