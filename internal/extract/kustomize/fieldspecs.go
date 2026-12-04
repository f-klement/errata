package kustomize

import (
	"slices"
	"strings"

	"github.com/f-klement/errata/internal/extract/core"
)

// walks is a set of kustomize's builtin transformers, a bit each, by the
// field specs each walks on every object of the build it runs over.
type walks uint16

const (
	// walkNameReference is the name reference transformer, which
	// kustomize runs over every build.
	walkNameReference walks = 1 << iota
	walkNamespace
	walkImages
	walkReplicas
	// walkCommonLabels is commonLabels and a labels entry with
	// includeSelectors, walkTemplateLabels one with includeTemplates.
	walkCommonLabels
	walkTemplateLabels
	walkAnnotations
)

// fieldSpec is a path of kustomize's FieldSpec, split at each / that is
// not escaped, and the group, version and kind of each object it walks:
// every object when none is given.
type fieldSpec struct {
	path []string
	gvks []id
}

// fieldSpecs are the field specs of each builtin transformer, by its bit,
// in the kustomize releases errata supports: kustomize v5.8.1 (api
// v0.21.1, embedded in kubectl v1.37) to v5.8.3 (api v0.21.3). Each
// table is the union of the two versions' internal/konfig/builtinpluginconsts:
// namereference.go, namespace.go, images.go, replicas.go,
// commonlabels.go with metadatalabels.go, templatelabels.go and
// commonannotations.go. They differ in two rows. v0.21.3's images.go adds
// spec/jobTemplate/spec/template/spec/volumes[]/image/reference. v0.21.1
// walks spec/volumeClaimTemplates[]/metadata/labels for includeTemplates,
// where v0.21.3 walks it for includeVolumeClaimTemplates, a key v0.21.1
// refuses, so a labels entry that states it fails (file.go,
// claimTemplatesFlag). A row only one version walks over-marks the other.
// Each line is a path, then the group/version/kind of each spec of that
// path, an empty part for one the spec leaves out, and nothing for a spec
// that selects every object. namePrefix, nameSuffix and a labels entry's
// metadata/labels walk only metadata, which every object errata reads
// holds as a mapping, so they have no row.
var fieldSpecs = map[walks][]fieldSpec{
	walkNameReference:  specsOf(nameReferenceSpecs),
	walkNamespace:      specsOf(namespaceSpecs),
	walkImages:         specsOf(imagesSpecs),
	walkReplicas:       specsOf(replicasSpecs),
	walkCommonLabels:   specsOf(commonLabelsSpecs),
	walkTemplateLabels: specsOf(templateLabelsSpecs),
	walkAnnotations:    specsOf(annotationsSpecs),
}

const (
	pods          = " //Deployment //ReplicaSet //DaemonSet //StatefulSet //Job"
	podsRC        = " //StatefulSet //Deployment //ReplicationController //Job //DaemonSet"
	templateKinds = " /v1/ReplicationController //Deployment //ReplicaSet //DaemonSet apps//StatefulSet batch//Job"
	affinityKinds = " apps//Deployment apps//StatefulSet"
)

const nameReferenceSpecs = `spec/scaleTargetRef/name //HorizontalPodAutoscaler
spec/volumes/configMap/name /v1/Pod
spec/containers/env/valueFrom/configMapKeyRef/name /v1/Pod
spec/initContainers/env/valueFrom/configMapKeyRef/name /v1/Pod
spec/containers/envFrom/configMapRef/name /v1/Pod
spec/initContainers/envFrom/configMapRef/name /v1/Pod
spec/volumes/projected/sources/configMap/name /v1/Pod
template/spec/volumes/configMap/name //PodTemplate
template/spec/containers/env/valueFrom/configMapKeyRef/name //PodTemplate
template/spec/initContainers/env/valueFrom/configMapKeyRef/name //PodTemplate
template/spec/containers/envFrom/configMapRef/name //PodTemplate
template/spec/initContainers/envFrom/configMapRef/name //PodTemplate
template/spec/volumes/projected/sources/configMap/name //PodTemplate
spec/template/spec/volumes/configMap/name` + pods + `
spec/template/spec/containers/env/valueFrom/configMapKeyRef/name` + pods + `
spec/template/spec/initContainers/env/valueFrom/configMapKeyRef/name` + pods + `
spec/template/spec/containers/envFrom/configMapRef/name` + pods + `
spec/template/spec/initContainers/envFrom/configMapRef/name` + pods + `
spec/template/spec/volumes/projected/sources/configMap/name` + pods + `
spec/jobTemplate/spec/template/spec/volumes/configMap/name //CronJob
spec/jobTemplate/spec/template/spec/volumes/projected/sources/configMap/name //CronJob
spec/jobTemplate/spec/template/spec/containers/env/valueFrom/configMapKeyRef/name //CronJob
spec/jobTemplate/spec/template/spec/initContainers/env/valueFrom/configMapKeyRef/name //CronJob
spec/jobTemplate/spec/template/spec/containers/envFrom/configMapRef/name //CronJob
spec/jobTemplate/spec/template/spec/initContainers/envFrom/configMapRef/name //CronJob
spec/configSource/configMap //Node
rules/resourceNames //Role //ClusterRole
metadata/annotations/nginx.ingress.kubernetes.io\/fastcgi-params-configmap //Ingress
spec/volumes/secret/secretName /v1/Pod
spec/containers/env/valueFrom/secretKeyRef/name /v1/Pod
spec/initContainers/env/valueFrom/secretKeyRef/name /v1/Pod
spec/containers/envFrom/secretRef/name /v1/Pod
spec/initContainers/envFrom/secretRef/name /v1/Pod
spec/imagePullSecrets/name /v1/Pod
spec/volumes/projected/sources/secret/name /v1/Pod
template/spec/volumes/secret/secretName //PodTemplate
template/spec/containers/env/valueFrom/secretKeyRef/name //PodTemplate
template/spec/initContainers/env/valueFrom/secretKeyRef/name //PodTemplate
template/spec/containers/envFrom/secretRef/name //PodTemplate
template/spec/initContainers/envFrom/secretRef/name //PodTemplate
template/spec/imagePullSecrets/name //PodTemplate
template/spec/volumes/projected/sources/secret/name //PodTemplate
spec/template/spec/volumes/secret/secretName` + pods + `
spec/template/spec/containers/env/valueFrom/secretKeyRef/name` + pods + ` serving.knative.dev/v1/Service
spec/template/spec/initContainers/env/valueFrom/secretKeyRef/name` + pods + `
spec/template/spec/containers/envFrom/secretRef/name` + pods + `
spec/template/spec/initContainers/envFrom/secretRef/name` + pods + `
spec/template/spec/imagePullSecrets/name` + pods + `
spec/template/spec/volumes/projected/sources/secret/name` + pods + `
spec/jobTemplate/spec/template/spec/volumes/secret/secretName //CronJob
spec/jobTemplate/spec/template/spec/volumes/projected/sources/secret/name //CronJob
spec/jobTemplate/spec/template/spec/containers/env/valueFrom/secretKeyRef/name //CronJob
spec/jobTemplate/spec/template/spec/initContainers/env/valueFrom/secretKeyRef/name //CronJob
spec/jobTemplate/spec/template/spec/containers/envFrom/secretRef/name //CronJob
spec/jobTemplate/spec/template/spec/initContainers/envFrom/secretRef/name //CronJob
spec/jobTemplate/spec/template/spec/imagePullSecrets/name //CronJob
spec/tls/secretName //Ingress
metadata/annotations/ingress.kubernetes.io\/auth-secret //Ingress
metadata/annotations/nginx.ingress.kubernetes.io\/auth-secret //Ingress
metadata/annotations/nginx.ingress.kubernetes.io\/auth-tls-secret //Ingress
imagePullSecrets/name //ServiceAccount
parameters/secretName //StorageClass
parameters/adminSecretName //StorageClass
parameters/userSecretName //StorageClass
parameters/secretRef //StorageClass
spec/azureFile/secretName //PersistentVolume
spec/serviceName apps//StatefulSet
spec/rules/http/paths/backend/serviceName //Ingress
spec/backend/serviceName //Ingress
spec/rules/http/paths/backend/service/name //Ingress
spec/defaultBackend/service/name //Ingress
spec/service/name apiregistration.k8s.io//APIService
webhooks/clientConfig/service admissionregistration.k8s.io//ValidatingWebhookConfiguration admissionregistration.k8s.io//MutatingWebhookConfiguration
roleRef/name rbac.authorization.k8s.io//RoleBinding rbac.authorization.k8s.io//ClusterRoleBinding
subjects rbac.authorization.k8s.io//RoleBinding rbac.authorization.k8s.io//ClusterRoleBinding
spec/serviceAccountName //Pod
spec/template/spec/serviceAccountName` + podsRC + `
spec/jobTemplate/spec/template/spec/serviceAccountName //CronJob
spec/volumes/persistentVolumeClaim/claimName //Pod
spec/template/spec/volumes/persistentVolumeClaim/claimName` + podsRC + `
spec/jobTemplate/spec/template/spec/volumes/persistentVolumeClaim/claimName //CronJob
spec/volumeName //PersistentVolumeClaim
spec/storageClassName //PersistentVolume //PersistentVolumeClaim
spec/volumeClaimTemplates/spec/storageClassName //StatefulSet
spec/priorityClassName //Pod
spec/template/spec/priorityClassName` + podsRC + `
spec/jobTemplate/spec/template/spec/priorityClassName //CronJob
spec/ingressClassName //Ingress
spec/policyName admissionregistration.k8s.io//ValidatingAdmissionPolicyBinding`

const namespaceSpecs = `metadata/name //Namespace
spec/service/namespace apiregistration.k8s.io//APIService
spec/conversion/webhook/clientConfig/service/namespace apiextensions.k8s.io//CustomResourceDefinition`

const imagesSpecs = `spec/containers[]/image
spec/initContainers[]/image
spec/volumes[]/image/reference
spec/template/spec/containers[]/image
spec/template/spec/initContainers[]/image
spec/template/spec/volumes[]/image/reference
spec/jobTemplate/spec/template/spec/volumes[]/image/reference`

const replicasSpecs = `spec/replicas //Deployment //ReplicationController //ReplicaSet //StatefulSet`

const templateLabelsSpecs = `metadata/labels
spec/template/metadata/labels` + templateKinds + `
spec/jobTemplate/metadata/labels batch//CronJob
spec/jobTemplate/spec/template/metadata/labels batch//CronJob
spec/volumeClaimTemplates[]/metadata/labels apps//StatefulSet`

const commonLabelsSpecs = `spec/selector /v1/Service /v1/ReplicationController
spec/selector/matchLabels //Deployment //ReplicaSet //DaemonSet apps//StatefulSet batch//Job policy//PodDisruptionBudget
spec/template/spec/affinity/podAffinity/preferredDuringSchedulingIgnoredDuringExecution/podAffinityTerm/labelSelector/matchLabels` + affinityKinds + `
spec/template/spec/affinity/podAffinity/requiredDuringSchedulingIgnoredDuringExecution/labelSelector/matchLabels` + affinityKinds + `
spec/template/spec/affinity/podAntiAffinity/preferredDuringSchedulingIgnoredDuringExecution/podAffinityTerm/labelSelector/matchLabels` + affinityKinds + `
spec/template/spec/affinity/podAntiAffinity/requiredDuringSchedulingIgnoredDuringExecution/labelSelector/matchLabels` + affinityKinds + `
spec/template/spec/topologySpreadConstraints/labelSelector/matchLabels` + affinityKinds + `
spec/jobTemplate/spec/selector/matchLabels batch//CronJob
spec/podSelector/matchLabels networking.k8s.io//NetworkPolicy
spec/ingress/from/podSelector/matchLabels networking.k8s.io//NetworkPolicy
spec/egress/to/podSelector/matchLabels networking.k8s.io//NetworkPolicy
` + templateLabelsSpecs

const annotationsSpecs = `metadata/annotations
spec/template/metadata/annotations /v1/ReplicationController //Deployment //ReplicaSet //DaemonSet //StatefulSet batch//Job
spec/jobTemplate/metadata/annotations batch//CronJob
spec/jobTemplate/spec/template/metadata/annotations batch//CronJob`

// specsOf are the field specs of text, a line each.
func specsOf(text string) []fieldSpec {
	var out []fieldSpec
	for _, line := range strings.Split(text, "\n") {
		words := strings.Fields(line)
		f := fieldSpec{path: splitPath(words[0])}
		for _, w := range words[1:] {
			parts := strings.SplitN(w, "/", 3)
			f.gvks = append(f.gvks, id{group: parts[0], version: parts[1], kind: parts[2]})
		}
		out = append(out, f)
	}
	return out
}

// splitPath is p split at each / as kyaml's PathSplitter splits it: a \/
// stays in its part, as a /.
func splitPath(p string) []string {
	parts := strings.Split(strings.ReplaceAll(p, `\/`, "\x00"), "/")
	for i := range parts {
		parts[i] = strings.ReplaceAll(parts[i], "\x00", "/")
	}
	return parts
}

// selects reports whether f walks the object of id i, as kustomize's
// isMatchGVK matches it: each of the group, version and kind a spec gives
// is i's.
func (f fieldSpec) selects(i id) bool {
	return len(f.gvks) == 0 || slices.ContainsFunc(f.gvks, func(g id) bool {
		return (g.group == "" || g.group == i.group) && (g.version == "" || g.version == i.version) && (g.kind == "" || g.kind == i.kind)
	})
}

// breaks is the set of builtin transformers whose walk kustomize refuses
// on d, the object of id i: those with a field spec that selects it and
// finds a scalar on its path, those whose own code reads a field of d
// that it cannot read (legacyBreaks, subjectsBreak, accountBreaks), and the
// images walk where the supported versions part (digestBreaks).
func breaks(d *core.Node, i id) walks {
	out := legacyBreaks(d, i) | digestBreaks(d) | subjectsBreak(d, i) | accountBreaks(d, i)
	for bit, specs := range fieldSpecs {
		if slices.ContainsFunc(specs, func(f fieldSpec) bool { return f.selects(i) && !walkable(d, f.path, bit == walkImages) }) {
			out |= bit
		}
	}
	return out
}

// legacyBreaks is the images walk when d, the object of id i, breaks the
// legacy filter the images transformer runs before its field specs
// (api/filters/imagetag/legacy.go): on every object but a
// CustomResourceDefinition, of any group, it reads each item of a list
// under a key containers or initContainers, at any depth, as a mapping,
// and refuses an item that is neither a mapping nor null, or an item
// whose image is a mapping or a list.
func legacyBreaks(d *core.Node, i id) walks {
	if i.kind == "CustomResourceDefinition" || !holdsField(d, unwalkedContainers) {
		return 0
	}
	return walkImages
}

// digestBreaks is the images walk when d holds an image whose digest the
// supported versions match apart (otherDigest), so the images entries
// that match it, and the value they set, differ between them.
func digestBreaks(d *core.Node) walks {
	if !holdsField(d, otherDigest) {
		return 0
	}
	return walkImages
}

// holdsField reports whether n holds, at any depth, a field of a mapping
// that bad reports. An alias shares its anchor's node, which kustomize
// expands and walks again; core.MaxExpanded bounds what that adds.
func holdsField(n *core.Node, bad func(key string, v *core.Node) bool) bool {
	if slices.ContainsFunc(n.Items, func(item *core.Node) bool { return holdsField(item, bad) }) {
		return true
	}
	for key, v := range n.Field {
		if bad(key, v) || holdsField(v, bad) {
			return true
		}
	}
	return false
}

// unwalkedContainers reports whether v, the value of key, is a list of
// containers the legacy filter refuses: an item that is neither a mapping
// nor null, or one with an image it cannot set (unsetImage).
func unwalkedContainers(key string, v *core.Node) bool {
	return (key == "containers" || key == "initContainers") && (!mappingsOrNulls(v) || slices.ContainsFunc(v.Items, unsetImage))
}

// unsetImage reports whether c, a container, has an image that is not a
// scalar, which the images transformer refuses to set ("expected
// ScalarNode"; filters/imagetag/updater.go, SetImageValue).
func unsetImage(c *core.Node) bool {
	image := c.Field["image"]
	return image != nil && image.Shape != core.Scalar
}

// otherDigest reports whether v, the value of key, may be an image whose
// digest is not sha256, which kustomize v5.8.1 (api v0.21.1) does not
// match an images entry by and v5.8.3 (api v0.21.3) does
// (internal/image/image.go, IsImageMatched): an image of a container or
// an image volume's reference with an at sign not followed by sha256:.
func otherDigest(key string, v *core.Node) bool {
	_, digest, ok := strings.Cut(v.Text, "@")
	return (key == "image" || key == "reference") && ok && !strings.HasPrefix(digest, "sha256:")
}

// mappingsOrNulls reports whether n is not a list, or a list whose every
// item is a mapping or null.
func mappingsOrNulls(n *core.Node) bool {
	return n.Shape != core.Sequence || !slices.ContainsFunc(n.Items, func(item *core.Node) bool { return item.Shape != core.Mapping && !null(item) })
}

// subjectsBreak is the name reference and namespace walks when d, the
// object of id i, is a RoleBinding or ClusterRoleBinding, of any group,
// whose subjects is neither missing, null nor a list of mappings. The
// name reference transformer, which every build runs, reads each subject
// of a RoleBinding as a map (resmap/reswrangler.go,
// getNamespacesForRoleBinding), and the namespace transformer's
// roleBindingHack reads subjects as a list of mappings. A scalar subjects
// with no namespace builds, so it is over-marked.
func subjectsBreak(d *core.Node, i id) walks {
	s := d.Field["subjects"]
	if i.kind != "RoleBinding" && i.kind != "ClusterRoleBinding" || s == nil || null(s) || mappings(s) {
		return 0
	}
	return walkNameReference | walkNamespace
}

// accountBreaks is the name reference walk when d, the object of id i, is
// a RoleBinding of rbac.authorization.k8s.io with a subject the name
// reference transformer refuses. The transformer reads the subjects of an
// object its referrer field specs select (namereferencetransformer.go,
// determineFilters), which for a RoleBinding are of that group. For a
// subject that states a namespace and a kind, getNamespacesForRoleBinding
// (resmap/reswrangler.go) casts the kind to a string, and panics on
// another value, and refuses a ServiceAccount whose namespace is not a
// string ("namespace is blank"). A ClusterRoleBinding is cluster scoped
// and returns before it reads its subjects.
func accountBreaks(d *core.Node, i id) walks {
	if i.group != "rbac.authorization.k8s.io" || i.kind != "RoleBinding" || !slices.ContainsFunc(list(d.Field["subjects"]), unreadAccount) {
		return 0
	}
	return walkNameReference
}

// unreadAccount reports whether s, a subject, is one
// getNamespacesForRoleBinding refuses. A string is a value yaml.v3 decodes
// as a string, which a timestamp is not: it decodes as a time.
func unreadAccount(s *core.Node) bool {
	ns, kind := s.Field["namespace"], s.Field["kind"]
	return ns != nil && kind != nil && (!plainString(kind) || kind.Text == "ServiceAccount" && !plainString(ns))
}

// plainString reports whether n is a string scalar that is not a
// timestamp.
func plainString(n *core.Node) bool {
	return n.Shape == core.Scalar && n.Type == core.TypeString && n.Form != core.FormDateTime
}

// mappings reports whether n is a list whose every item is a mapping.
func mappings(n *core.Node) bool {
	return n.Shape == core.Sequence && !slices.ContainsFunc(n.Items, func(item *core.Node) bool { return item.Shape != core.Mapping })
}

// walkable reports whether kustomize's fieldspec Filter walks path from
// n without refusing it: it stops at a field that is missing or null and
// at the end of the path, takes each item of a list on the same path, and
// a field of a mapping on the rest, and refuses anything else, a scalar
// where the path goes on ("expected sequence or mapping node"). A [] at
// the end of a part only hints a list, and matches a field of the name.
// With scalar, the images walk's, it refuses too a field at the end of
// the path that is a mapping or a list, which the images transformer
// cannot set (unsetImage).
func walkable(n *core.Node, path []string, scalar bool) bool {
	switch {
	case n == nil || null(n):
		return true
	case len(path) == 0:
		return !scalar || n.Shape == core.Scalar
	case n.Shape == core.Sequence:
		return !slices.ContainsFunc(n.Items, func(item *core.Node) bool { return !walkable(item, path, scalar) })
	case n.Shape == core.Mapping:
		return walkable(n.Field[strings.TrimSuffix(path[0], "[]")], path[1:], scalar)
	}
	return false
}

// walked is the set of builtin transformers top, a kustomization file,
// runs whose field specs may meet a field kustomize cannot walk: its
// namespace, images (and imageTags), replicas, commonLabels and
// commonAnnotations, and for each labels entry with pairs, the field
// specs its flags add. A flag counts when it is stated, true or not,
// which may count a walk kustomize does not take, and leaves a value not
// literal only where an object breaks it.
func walked(top *core.Node) walks {
	var out walks
	for key, bit := range map[string]walks{"namespace": walkNamespace, "images": walkImages, "imageTags": walkImages,
		"replicas": walkReplicas, "commonLabels": walkCommonLabels, "commonAnnotations": walkAnnotations} {
		if holdsAny(top, []string{key}) {
			out |= bit
		}
	}
	for _, item := range list(top.Field["labels"]) {
		if holdsAny(item, []string{"pairs"}) {
			out |= labelWalks(item)
		}
	}
	return out
}

// labelWalks is the set of field specs the flags of item, a labels entry,
// add to its metadata/labels.
func labelWalks(item *core.Node) walks {
	var out walks
	for key, bit := range map[string]walks{"includeSelectors": walkCommonLabels, "includeTemplates": walkTemplateLabels} {
		if stated(item.Field[key]) {
			out |= bit
		}
	}
	return out
}

// walkFields runs the walks of k, a kustomization file, and of the name
// reference transformer, which every build runs, over the objects of ss,
// and leaves no value literal where an object breaks one.
func (w *walk) walkFields(k *kfile, ss []*stream) {
	ws := k.walks | walkNameReference
	w.loose = w.loose || slices.ContainsFunc(ss, func(s *stream) bool {
		return slices.ContainsFunc(s.objs, func(o resource) bool { return o.breaks&ws != 0 })
	})
}
