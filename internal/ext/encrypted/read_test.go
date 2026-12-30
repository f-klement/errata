package encrypted

import (
	"fmt"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/f-klement/errata/internal/plugin/accepttest"
)

// enc is a value as sops writes an encrypted one.
const enc = "ENC[AES256_GCM,data:3q2+7w==,iv:AAAAAAAAAAAAAAAAAAAAAA==,tag:BBBBBBBBBBBBBBBBBBBBBB==,type:str]"

// sopsSecret is a Kubernetes Secret encrypted with sops as Flux's docs
// have it: only data and stringData encrypted, for an age recipient and
// a KMS key.
var sopsSecret = strings.ReplaceAll(`apiVersion: v1
kind: Secret
metadata:
    name: db
    namespace: prod
type: Opaque
stringData:
    password: ENC
    user: ENC
data:
    ca.crt: ENC
sops:
    kms:
        - arn: arn:aws:kms:eu-west-1:111122223333:key/abcd
          created_at: "2026-11-01T10:00:00Z"
          enc: AQICAHh
          aws_profile: ""
    age:
        - recipient: age1ql3z7hjy54pw3hyww5ayyfg7zqgvc7w3j2elw8zmrj2kg5sfn9aqmcac8p
          enc: |
            -----BEGIN AGE ENCRYPTED FILE-----
            YWdl
            -----END AGE ENCRYPTED FILE-----
    lastmodified: "2026-11-01T10:00:05Z"
    mac: ENC
    encrypted_regex: ^(data|stringData)$
    version: 3.13.3
`, "ENC", enc)

// sopsJSON is a JSON file with the default rule: every value but under a
// key that ends in _unencrypted is encrypted.
var sopsJSON = strings.ReplaceAll(`{
    "db": {
        "password": "ENC",
        "host_unencrypted": "db.internal",
        "ports": ["ENC", "ENC"]
    },
    "empty": "",
    "sops": {
        "pgp": [
            {
                "created_at": "2026-10-01T09:00:00Z",
                "enc": "-----BEGIN PGP MESSAGE-----\n\n-----END PGP MESSAGE-----\n",
                "fp": "FBC7B9E2A4F9289AC0C1D4843D16CEE4A27381B4"
            }
        ],
        "lastmodified": "2026-10-01T09:00:00Z",
        "mac": "ENC",
        "version": "3.13.3"
    }
}
`, "ENC", enc)

// sopsEnv is a dotenv file sops encrypted, its metadata flattened.
var sopsEnv = strings.ReplaceAll(`API_TOKEN=ENC
#ENC
DEBUG_unencrypted=true
sops_age__list_0__map_enc=-----BEGIN AGE ENCRYPTED FILE-----\nYWdl\n-----END AGE ENCRYPTED FILE-----\n
sops_age__list_0__map_recipient=age1ql3z7hjy54pw3hyww5ayyfg7zqgvc7w3j2elw8zmrj2kg5sfn9aqmcac8p
sops_age__list_1__map_recipient=age1second
sops_lastmodified=2026-11-02T08:00:00Z
sops_mac=ENC
sops_unencrypted_suffix=_unencrypted
sops_version=3.13.3
`, "ENC", enc)

// sopsINI is an INI file sops encrypted, its metadata in [sops].
var sopsINI = strings.ReplaceAll(`[database]
password = ENC
host_unencrypted = db.internal

[sops]
kms__list_0__map_arn = arn:aws:kms:eu-west-1:111122223333:key/abcd
kms__list_0__map_created_at = 2026-11-03T07:00:00Z
kms__list_0__map_enc = AQICAHh
lastmodified = 2026-11-03T07:00:00Z
mac = ENC
version = 3.13.3
`, "ENC", enc)

// sealed is a SealedSecret as kubeseal writes one, namespace-wide.
const sealed = `apiVersion: bitnami.com/v1alpha1
kind: SealedSecret
metadata:
  name: db
  namespace: prod
  annotations:
    sealedsecrets.bitnami.com/namespace-wide: "true"
spec:
  encryptedData:
    password: AgBy3i4OJSWK+PiTySYZZA==
    user: AgAKAoiQm7xFtFqSJ8TqDE==
  template:
    metadata:
      name: db
      namespace: prod
      labels:
        app.kubernetes.io/name: api
      annotations:
        sealedsecrets.bitnami.com/namespace-wide: "true"
    type: Opaque
    data:
      url: postgres://{{ .user }}@db/app
      region: eu-west-1
`

// deployment reads three keys of the Secret db, one of them optional, and
// one of the Secret tls through a volume.
const deployment = `apiVersion: apps/v1
kind: Deployment
metadata:
  name: api
  namespace: prod
spec:
  template:
    spec:
      initContainers:
        - name: migrate
          env:
            - name: DB_USER
              valueFrom:
                secretKeyRef: {name: db, key: user}
      containers:
        - name: web
          env:
            - name: PORT
              value: "8080"
            - name: DB_PASSWORD
              valueFrom:
                secretKeyRef:
                  name: db
                  key: password
            - name: DB_REPLICA
              valueFrom:
                secretKeyRef:
                  name: db
                  key: replica
                  optional: true
      volumes:
        - name: certs
          secret:
            secretName: tls
            items:
              - key: tls.crt
                path: cert.pem
        - name: bundle
          projected:
            sources:
              - secret:
                  name: db
                  items:
                    - key: url
                      path: url
`

// The reads of a SOPS file in each format sops writes: the key paths of
// its data and nothing of its metadata, each value sops holds encrypted
// not literal, the master keys and lastmodified. Planted breaks, each its
// row's: loadTree leaving sops in the document; mark not marking an
// encrypted value; pathText writing a key with a dot bare; groupKeys
// reading the list's items out of order; tokenize reading __list_ as a
// key; loadINI keeping [sops] as data; leaves calling a mapping a leaf.
func TestTheReadsOfASOPSFile(t *testing.T) {
	for _, c := range []struct {
		name, spec, file, data string
		want                   []string
	}{
		{"YAML keys", `{"read": "keys"}`, "db.yaml", sopsSecret, []string{
			"db.yaml:1=apiVersion [apiVersion]", "db.yaml:2=kind [kind]", "db.yaml:4=metadata.name [name]",
			"db.yaml:5=metadata.namespace [namespace]", "db.yaml:6=type [type]", "db.yaml:8=stringData.password [password]",
			"db.yaml:9=stringData.user [user]", "db.yaml:11=data['ca.crt'] [ca.crt]"}},
		{"YAML values", `{"read": "values", "path": "stringData[*]"}`, "db.yaml", sopsSecret, []string{
			"db.yaml:8~=ENC[AES256_GCM]", "db.yaml:9~=ENC[AES256_GCM]"}},
		{"YAML plain values", `{"read": "values", "path": "metadata.name"}`, "db.yaml", sopsSecret, []string{"db.yaml:4=db"}},
		{"YAML recipients", `{"read": "recipients"}`, "db.yaml", sopsSecret, []string{
			"db.yaml:14=arn:aws:kms:eu-west-1:111122223333:key/abcd [kms]",
			"db.yaml:19=age1ql3z7hjy54pw3hyww5ayyfg7zqgvc7w3j2elw8zmrj2kg5sfn9aqmcac8p [age]"}},
		{"YAML recipients of a type", `{"read": "recipients", "type": "age"}`, "db.yaml", sopsSecret, []string{
			"db.yaml:19=age1ql3z7hjy54pw3hyww5ayyfg7zqgvc7w3j2elw8zmrj2kg5sfn9aqmcac8p [age]"}},
		{"YAML lastmodified", `{"read": "lastmodified"}`, "db.yaml", sopsSecret, []string{"db.yaml:24=2026-11-01T10:00:05Z [lastmodified]"}},
		{"JSON keys", `{"read": "keys"}`, "app.json", sopsJSON, []string{
			"app.json:3=db.password [password]", "app.json:4=db.host_unencrypted [host_unencrypted]",
			"app.json:5=db.ports[0]", "app.json:5=db.ports[1]", "app.json:7=empty [empty]"}},
		{"JSON values", `{"read": "values", "path": "db.password"}`, "app.json", sopsJSON, []string{"app.json:3~=ENC[AES256_GCM]"}},
		{"JSON plain values", `{"read": "values", "path": "db.host_unencrypted"}`, "app.json", sopsJSON, []string{"app.json:4=db.internal"}},
		{"JSON items", `{"read": "values", "path": "db.ports[1]"}`, "app.json", sopsJSON, []string{"app.json:5~=ENC[AES256_GCM]"}},
		{"JSON recipients", `{"read": "recipients"}`, "app.json", sopsJSON, []string{"app.json:13=FBC7B9E2A4F9289AC0C1D4843D16CEE4A27381B4 [pgp]"}},
		{"dotenv keys", `{"read": "keys"}`, "app.env", sopsEnv, []string{"app.env:1=API_TOKEN [API_TOKEN]", "app.env:3=DEBUG_unencrypted [DEBUG_unencrypted]"}},
		{"dotenv values", `{"read": "values", "path": "[*]"}`, "app.env", sopsEnv, []string{"app.env:1~=ENC[AES256_GCM]", "app.env:3=true"}},
		{"dotenv recipients", `{"read": "recipients"}`, "app.env", sopsEnv, []string{
			"app.env:5=age1ql3z7hjy54pw3hyww5ayyfg7zqgvc7w3j2elw8zmrj2kg5sfn9aqmcac8p [age]", "app.env:6=age1second [age]"}},
		{"dotenv lastmodified", `{"read": "lastmodified"}`, "app.env", sopsEnv, []string{"app.env:7=2026-11-02T08:00:00Z [lastmodified]"}},
		{"INI keys", `{"read": "keys"}`, "app.ini", sopsINI, []string{"app.ini:2=database.password [password]", "app.ini:3=database.host_unencrypted [host_unencrypted]"}},
		{"INI values", `{"read": "values", "path": "database.password"}`, "app.ini", sopsINI, []string{"app.ini:2~=ENC[AES256_GCM]"}},
		{"INI recipients", `{"read": "recipients", "type": "kms"}`, "app.ini", sopsINI, []string{"app.ini:6=arn:aws:kms:eu-west-1:111122223333:key/abcd [kms]"}},
		{"INI lastmodified", `{"read": "lastmodified"}`, "app.ini", sopsINI, []string{"app.ini:9=2026-11-03T07:00:00Z [lastmodified]"}},
		{"a file that is no SOPS file", `{"read": "recipients"}`, "plain.yaml", "a: 1\n", []string{"no value: none of the 1 files is a SOPS file"}},
		{"name leaves a SOPS file out", `{"read": "keys", "name": "db"}`, "db.yaml", sopsSecret, []string{"no value: none of the 1 files is a SOPS file or holds a SealedSecret named \"db\""}},
	} {
		same(t, c.name, ext.Extract(t, c.spec, accepttest.File(c.file, c.data)), c.want...)
	}
}

// What the kind reads of a SealedSecret: the keys of its encryptedData,
// its scope from its own annotations, and its values, the ciphertext and
// a template value with {{ not literal, the ciphertext read as <sealed>.
// Planted breaks, each its row's: sealedKeys reading the template's data;
// scope reading the template's annotations; hideSealed leaving
// encryptedData literal; markTemplated leaving a {{ template literal;
// keeps ignoring name; annotatedScope taking any annotation text as the
// wider scope (R3, the rows false and True); objectsOf taking a
// SealedSecret of any apiVersion (R7); keeps dropping an object whose name
// is computed; v1Data refusing a null spec.data; markTemplated leaving a
// scope annotation literal; markComputed leaving literal what an object
// of a computed kind holds.
func TestTheReadsOfASealedSecret(t *testing.T) {
	other := strings.NewReplacer("name: db", "name: cache", "namespace-wide", "cluster-wide").Replace(sealed)
	both := sealed + "---\n" + other
	strict := strings.Replace(sealed, "    sealedsecrets.bitnami.com/namespace-wide: \"true\"\nspec", "    other: x\nspec", 1)
	annotated := func(a string) string { return strings.Replace(sealed, `namespace-wide: "true"`, a, 1) }
	computedName := strings.Replace(other, "  name: cache\n", "  name: \"{{ .Release.Name }}\"\n", 1)
	for _, c := range []struct {
		name, spec, data string
		want             []string
	}{
		{"keys", `{"read": "keys"}`, sealed, []string{
			`s.yaml:10=password [password] {SealedSecret "prod/db"}`, `s.yaml:11=user [user] {SealedSecret "prod/db"}`}},
		{"keys of one name", `{"read": "keys", "name": "cache"}`, both, []string{
			`s.yaml:34=password [password] {SealedSecret "prod/cache"}`, `s.yaml:35=user [user] {SealedSecret "prod/cache"}`}},
		{"scope", `{"read": "scope"}`, both, []string{
			`s.yaml:7=namespace-wide {SealedSecret "prod/db"}`, `s.yaml:31=cluster-wide {SealedSecret "prod/cache"}`}},
		{"strict scope", `{"read": "scope"}`, strict, []string{`s.yaml:1=strict {SealedSecret "prod/db"}`}},
		{"cluster-wide false", `{"read": "scope"}`, annotated(`cluster-wide: "false"`), []string{`s.yaml:1=strict {SealedSecret "prod/db"}`}},
		{"cluster-wide True", `{"read": "scope"}`, annotated(`cluster-wide: "True"`), []string{`s.yaml:1=strict {SealedSecret "prod/db"}`}},
		{"a scope a chart computes", `{"read": "scope"}`, annotated(`cluster-wide: "{{ .Values.wide }}"`), []string{`s.yaml:7~=cluster-wide {SealedSecret "prod/db"}`}},
		{"another apiVersion", `{"read": "keys"}`, strings.Replace(sealed, "bitnami.com/v1alpha1", "bitnami.com/v1alpha2", 1), []string{"no value: none of the 1 files is a SOPS file or holds a SealedSecret"}},
		{"a null spec.data", `{"read": "keys"}`, strings.Replace(sealed, "spec:\n  encryptedData:", "spec:\n  data: null\n  encryptedData:", 1), []string{
			`s.yaml:11=password [password] {SealedSecret "prod/db"}`, `s.yaml:12=user [user] {SealedSecret "prod/db"}`}},
		{"a name the file computes", `{"read": "scope", "name": "db"}`, sealed + "---\n" + computedName, []string{
			`s.yaml:7=namespace-wide {SealedSecret "prod/db"}`, `s.yaml:31~=cluster-wide {SealedSecret}`}},
		{"values of a computed kind", `{"read": "values", "path": "spec.template.data.region"}`, strings.Replace(sealed, "kind: SealedSecret", "kind: !Ref K", 1), []string{
			`s.yaml:23~=eu-west-1 {SealedSecret}`}},
		{"encrypted values", `{"read": "values", "path": "spec.encryptedData.password"}`, sealed, []string{
			`s.yaml:10~=<sealed> {SealedSecret "prod/db"}`}},
		{"template metadata", `{"read": "values", "path": "spec.template.metadata.labels['app.kubernetes.io/name']"}`, sealed, []string{
			`s.yaml:17=api {SealedSecret "prod/db"}`}},
		{"template data", `{"read": "values", "path": "spec.template.data[*]"}`, sealed, []string{
			`s.yaml:22~=postgres://{{ .user }}@db/app {SealedSecret "prod/db"}`, `s.yaml:23=eu-west-1 {SealedSecret "prod/db"}`}},
		{"no SealedSecret", `{"read": "scope"}`, deployment, []string{"no value: none of the 1 files holds a SealedSecret"}},
	} {
		same(t, c.name, ext.Extract(t, c.spec, accepttest.File("s.yaml", c.data)), c.want...)
	}
}

// The ready-made rule's two reads: name/key of each key a Secret source
// makes, and of each key a workload reads, after the namespace when the
// object writes one. Planted breaks, each its row's: secretKeys leaving
// the template's data out; removed keeping a key the template sets to
// null; keyRef keeping an optional reference; keyRef dropping one marked
// optional: false (R4); volumeRefs leaving projected sources out; the
// reading's secretKeys passing over a SOPS file, as sealed does;
// idNotLiteral ignoring an encrypted name; objectsOf taking a
// SealedSecret of any apiVersion (R7); secretName leaving the namespace
// out; markTemplated leaving a reference's name, or a namespace,
// literal; groupKeys reading a key that holds {{ as literal; the
// reading's secretRefs dropping a reference whose name is computed, and
// keeps an object whose name is.
func TestSecretKeysAndReferences(t *testing.T) {
	nulled := strings.Replace(sealed, "      region: eu-west-1\n", "      region: eu-west-1\n      user: null\n", 1)
	encName := strings.Replace(sopsSecret, "name: db", "name: "+enc, 1)
	encName = strings.Replace(encName, "encrypted_regex: ^(data|stringData)$", "encrypted_regex: ^(data|stringData|name)$", 1)
	noNamespace := strings.Replace(sopsSecret, "    namespace: prod\n", "", 1)
	required := strings.Replace(deployment, "optional: true", "optional: false", 1)
	charted := strings.NewReplacer("secretKeyRef: {name: db, key: user}", `secretKeyRef: {name: "{{ .Release.Name }}-db", key: user}`,
		"  namespace: prod\n", "  namespace: \"{{ .Release.Namespace }}\"\n").Replace(deployment)
	keyed := "apiVersion: v1\nkind: Secret\nmetadata: {name: db}\nstringData:\n  \"{{ .Values.key }}\": x\n"
	for _, c := range []struct {
		name, spec, file, data string
		want                   []string
	}{
		{"a SealedSecret", `{"read": "secret_keys"}`, "s.yaml", sealed, []string{
			`s.yaml:10=prod/db/password [password] {SealedSecret "prod/db"}`, `s.yaml:11=prod/db/user [user] {SealedSecret "prod/db"}`,
			`s.yaml:22=prod/db/url [url] {SealedSecret "prod/db"}`, `s.yaml:23=prod/db/region [region] {SealedSecret "prod/db"}`}},
		{"a key the template removes", `{"read": "secret_keys"}`, "s.yaml", nulled, []string{
			`s.yaml:10=prod/db/password [password] {SealedSecret "prod/db"}`,
			`s.yaml:22=prod/db/url [url] {SealedSecret "prod/db"}`, `s.yaml:23=prod/db/region [region] {SealedSecret "prod/db"}`}},
		{"a SealedSecret of another apiVersion", `{"read": "secret_keys"}`, "s.yaml", strings.Replace(sealed, "bitnami.com/v1alpha1", "bitnami.com/v1", 1), []string{
			"no value: none of the 1 files holds a Secret or a SealedSecret"}},
		{"a SOPS Secret", `{"read": "secret_keys"}`, "db.yaml", sopsSecret, []string{
			`db.yaml:11=prod/db/ca.crt [ca.crt] {Secret "prod/db"}`, `db.yaml:8=prod/db/password [password] {Secret "prod/db"}`, `db.yaml:9=prod/db/user [user] {Secret "prod/db"}`}},
		{"a Secret that writes no namespace", `{"read": "secret_keys"}`, "db.yaml", noNamespace, []string{
			`db.yaml:10=db/ca.crt [ca.crt] {Secret "db"}`, `db.yaml:7=db/password [password] {Secret "db"}`, `db.yaml:8=db/user [user] {Secret "db"}`}},
		{"a SOPS Secret whose name is encrypted", `{"read": "secret_keys"}`, "db.yaml", encName, []string{
			"db.yaml:11~=prod/ENC[AES256_GCM]/ca.crt [ca.crt] {Secret}", "db.yaml:8~=prod/ENC[AES256_GCM]/password [password] {Secret}", "db.yaml:9~=prod/ENC[AES256_GCM]/user [user] {Secret}"}},
		{"an encrypted name kept by a name", `{"read": "secret_keys", "name": "db"}`, "db.yaml", encName, []string{
			"db.yaml:11~=prod/ENC[AES256_GCM]/ca.crt [ca.crt] {Secret}", "db.yaml:8~=prod/ENC[AES256_GCM]/password [password] {Secret}", "db.yaml:9~=prod/ENC[AES256_GCM]/user [user] {Secret}"}},
		{"a key a chart computes", `{"read": "secret_keys"}`, "k.yaml", keyed, []string{
			`k.yaml:5~=db/{{ .Values.key }} [{{ .Values.key }}] {Secret "db"}`}},
		{"references", `{"read": "secret_refs"}`, "d.yaml", deployment, []string{
			`d.yaml:24=prod/db/password [password] {Deployment "prod/api" container "web"}`,
			`d.yaml:14=prod/db/user [user] {Deployment "prod/api" init container "migrate"}`,
			`d.yaml:36=prod/tls/tls.crt [tls.crt] {Deployment "prod/api" volume "certs"}`,
			`d.yaml:44=prod/db/url [url] {Deployment "prod/api" volume "bundle"}`}},
		{"a reference optional: false", `{"read": "secret_refs", "name": "db"}`, "d.yaml", required, []string{
			`d.yaml:24=prod/db/password [password] {Deployment "prod/api" container "web"}`,
			`d.yaml:29=prod/db/replica [replica] {Deployment "prod/api" container "web"}`,
			`d.yaml:14=prod/db/user [user] {Deployment "prod/api" init container "migrate"}`,
			`d.yaml:44=prod/db/url [url] {Deployment "prod/api" volume "bundle"}`}},
		{"references a chart computes", `{"read": "secret_refs", "name": "tls"}`, "d.yaml", charted, []string{
			`d.yaml:14~={{ .Release.Namespace }}/{{ .Release.Name }}-db/user [user] {Deployment "{{ .Release.Namespace }}/api" init container "migrate"}`,
			`d.yaml:36~={{ .Release.Namespace }}/tls/tls.crt [tls.crt] {Deployment "{{ .Release.Namespace }}/api" volume "certs"}`}},
		{"references to one Secret", `{"read": "secret_refs", "name": "tls"}`, "d.yaml", deployment, []string{
			`d.yaml:36=prod/tls/tls.crt [tls.crt] {Deployment "prod/api" volume "certs"}`}},
		{"no reference", `{"read": "secret_refs"}`, "s.yaml", sealed, []string{"no value: none of the 1 files holds a workload that reads a key of a Secret"}},
	} {
		same(t, c.name, ext.Extract(t, c.spec, accepttest.File(c.file, c.data)), c.want...)
	}
}

// A file sops or the controller would refuse, or would read otherwise than
// errata reads it, makes the rule unknown with the reason and the line.
// Each row's planted break is its own guard removed, but where named: the
// rows of a tag that makes a mapping where a reference may be fail on
// opaque passing a tagged mapping, as it did before.
func TestAFileTheKindCannotVouchForIsRefused(t *testing.T) {
	meta := "sops:\n  age:\n    - recipient: age1x\n  lastmodified: \"2026-11-01T10:00:00Z\"\n"
	envMeta := "sops_age__list_0__map_recipient=age1x\nsops_lastmodified=2026-11-01T10:00:00Z\n"
	iniMeta := "[sops]\nage__list_0__map_recipient = age1x\nlastmodified = 2026-11-01T10:00:00Z\n"
	workloadOf := func(kind string) string {
		return "apiVersion: apps/v1\nkind: " + kind + "\nmetadata: {name: api}\nspec:\n  template:\n    spec:\n      containers:\n        - name: web\n"
	}
	pod := func(containers, volumes string) string {
		return "apiVersion: apps/v1\nkind: Deployment\nmetadata: {name: api}\nspec:\n  template:\n    spec:\n      containers:" + containers + "\n      volumes:" + volumes + "\n"
	}
	web := "\n        - name: web\n          env:"
	env := web + "\n            - name: A\n              valueFrom:"
	vol := "\n        - name: v\n          "
	for _, c := range []struct{ name, spec, file, data, want string }{
		{"a binary name", `{"read": "keys"}`, "secrets.txt", "a=b\n", "secrets.txt: the kind reads YAML (.yaml, .yml), JSON (.json), dotenv (.env) and INI (.ini) files"},
		{"YAML that does not parse", `{"read": "keys"}`, "a.yaml", "a: [\n", "a.yaml"},
		{"sops that is no mapping", `{"read": "keys"}`, "a.yaml", "a: 1\nsops: 3\n", `a.yaml:2: the sops entry is the value "3", not a mapping`},
		{"no lastmodified", `{"read": "keys"}`, "a.yaml", "sops:\n  age:\n    - recipient: age1x\n", "a.yaml:2: the sops metadata has no lastmodified"},
		{"lastmodified no time", `{"read": "keys"}`, "a.yaml", strings.Replace(meta, "2026-11-01T10:00:00Z", "yesterday", 1), `a.yaml:4: lastmodified is "yesterday", which is no RFC 3339 time`},
		{"lastmodified a number", `{"read": "keys"}`, "a.yaml", strings.Replace(meta, `"2026-11-01T10:00:00Z"`, "2026", 1), "a.yaml:4: the sops metadata's lastmodified is 2026, not text"},
		{"two rules", `{"read": "keys"}`, "a.yaml", meta + "  encrypted_regex: ^data$\n  unencrypted_suffix: _plain\n", "sets both unencrypted_suffix and encrypted_regex"},
		{"no master key", `{"read": "keys"}`, "a.yaml", "sops:\n  lastmodified: \"2026-11-01T10:00:00Z\"\n  age: []\n", "a.yaml:2: the sops metadata names no master key"},
		{"a key group that is no list", `{"read": "keys"}`, "a.yaml", "sops:\n  lastmodified: \"2026-11-01T10:00:00Z\"\n  key_groups: {}\n", "a.yaml:3: the sops metadata's key_groups is a mapping, not a list"},
		{"a creation time that is none", `{"read": "keys"}`, "a.yaml", "sops:\n  lastmodified: \"2026-11-01T10:00:00Z\"\n  kms:\n    - arn: k\n      created_at: soon\n", `a.yaml:5: the kms key's created_at is "soon"`},
		{"a key list that is no list", `{"read": "keys"}`, "a.yaml", "sops:\n  lastmodified: \"2026-11-01T10:00:00Z\"\n  age: age1x\n", `a.yaml:3: the sops metadata's age is the value "age1x", not a list`},
		{"a plain value sops would decrypt", `{"read": "keys"}`, "a.yaml", "password: hunter2\n" + meta, `a.yaml:1: sops cannot decrypt the file: the value at "password" is written plain, and the file's unencrypted_suffix "_unencrypted" has sops encrypt it`},
		{"a number sops would decrypt", `{"read": "keys"}`, "a.yaml", "port: 5432\n" + meta, `a.yaml:1: sops cannot decrypt the file: the value at "port" is written plain`},
		{"a dotenv line with no =", `{"read": "keys"}`, "a.env", "A\n" + envMeta, "a.env:1: the line has no =, so sops refuses the file"},
		{"a dotenv key twice", `{"read": "keys"}`, "a.env", "A=" + enc + "\nA=" + enc + "\n" + envMeta, `a.env:2: the key "A" is written again, first on line 1`},
		{"a dotenv blank line in CRLF", `{"read": "keys"}`, "a.env", "A=" + enc + "\r\n\r\n" + envMeta, "a.env:2: the line has no ="},
		{"a lone CR", `{"read": "keys"}`, "a.env", "A=x\rB=y\n", "a.env:1: a CR that no LF follows"},
		{"a byte order mark", `{"read": "keys"}`, "a.ini", "\ufeff[a]\nb = c\n", "a.ini:1: the file starts with a byte order mark"},
		{"bytes not UTF-8", `{"read": "keys"}`, "a.env", "A=\xff\n", "a.env:1: "},
		{"a metadata list with a gap", `{"read": "keys"}`, "a.env", "sops_age__list_1__map_recipient=age1x\nsops_lastmodified=2026-11-01T10:00:00Z\n", "a.env:1: a list of the sops metadata has no item 0"},
		{"metadata both value and mapping", `{"read": "keys"}`, "a.env", envMeta + "sops_age=x\n", "writes a value and a mapping or a list at one place"},
		{"an INI value in triple quotes", `{"read": "keys"}`, "a.ini", "[a]\nb = \"\"\"x\n" + iniMeta, `a.ini:2: the value is in """`},
		{"an INI value in backquotes", `{"read": "keys"}`, "a.ini", "[a]\nb = `x`\n" + iniMeta, "a.ini:2: the value is in `"},
		{"an INI continuation", `{"read": "keys"}`, "a.ini", "[a]\nb = x \\\n" + iniMeta, "a.ini:2: the value ends in a backslash"},
		{"an INI key twice", `{"read": "keys"}`, "a.ini", "[a]\nb = " + enc + "\nb = " + enc + "\n" + iniMeta, `a.ini:3: the key "b" is written again in [a], first on line 2`},
		{"an INI section twice", `{"read": "keys"}`, "a.ini", "[a]\nb = " + enc + "\n[a]\n" + iniMeta, "a.ini:3: the section [a] is written again, first on line 1"},
		{"an INI auto key", `{"read": "keys"}`, "a.ini", "[a]\n- = x\n", "a.ini:2: the key is -"},
		{"an INI line with no =", `{"read": "keys"}`, "a.ini", "[a]\nb\n", "a.ini:2: the line has no key before an = or a :"},
		{"an INI section with no ]", `{"read": "keys"}`, "a.ini", "[a\n", "a.ini:1: the section has no ]"},
		{"an INI section with no name", `{"read": "keys"}`, "a.ini", "[]\n", "a.ini:1: the section has no name"},
		{"an INI key in quotes", `{"read": "keys"}`, "a.ini", "[a]\n\"b\" = c\n", "a.ini:2: the key is in quotes"},
		{"a SealedSecret of the old form", `{"read": "keys"}`, "s.yaml", "apiVersion: bitnami.com/v1alpha1\nkind: SealedSecret\nmetadata: {name: db}\nspec:\n  data: AgB=\n", "s.yaml:5: the SealedSecret seals the whole Secret in spec.data"},
		{"encryptedData that is no mapping", `{"read": "keys"}`, "s.yaml", "apiVersion: bitnami.com/v1alpha1\nkind: SealedSecret\nmetadata: {name: db}\nspec:\n  encryptedData: [a]\n", "s.yaml:5: the SealedSecret's spec.encryptedData is a list, not a mapping"},
		{"a scope annotation unquoted", `{"read": "scope"}`, "s.yaml", strings.Replace(sealed, `namespace-wide: "true"`, "namespace-wide: true", 1), `s.yaml:7: the annotation sealedsecrets.bitnami.com/namespace-wide is the value "true", and Kubernetes takes only a string`},
		{"a workload of a computed kind", `{"read": "secret_refs"}`, "d.yaml", workloadOf("!Ref K"), "d.yaml: the object at line 1 holds containers or volumes at spec.template.spec"},
		{"a document the file only computes", `{"read": "secret_keys"}`, "d.yaml", "--- !Include secrets.yaml\n", "is a node the file only computes"},
		{"a tagged value sops would decrypt", `{"read": "keys"}`, "a.yaml", "a: !vault x\n" + meta, `a.yaml:1: sops cannot decrypt the file: the value at "a" is written plain`},
		{"an empty key_groups", `{"read": "keys"}`, "a.yaml", "sops:\n  lastmodified: \"2026-11-01T10:00:00Z\"\n  key_groups: []\n", "a.yaml:2: the sops metadata names no master key"},
		{"references in an included document", `{"read": "secret_refs"}`, "d.yaml", "--- !Include pods.yaml\n", "is a node the file only computes"},
		{"computed containers", `{"read": "secret_refs"}`, "d.yaml", pod(" !Ref cs", " []"), "d.yaml: the object at line 1 holds the value \"cs\" at spec.template.spec.containers (line 7)"},
		{"a computed container", `{"read": "secret_refs"}`, "d.yaml", pod("\n        - !Ref c", " []"), "d.yaml: the object at line 1 holds the value \"c\" at spec.template.spec.containers (line 8)"},
		{"a computed env", `{"read": "secret_refs"}`, "d.yaml", pod(web+" !Ref envs", " []"), "d.yaml:9: the env is a node the file only computes"},
		{"an env a tag makes of a mapping", `{"read": "secret_refs"}`, "d.yaml", pod(web+" !Merge {a: b}", " []"), "d.yaml:9: the env is a node the file only computes"},
		{"a computed env entry", `{"read": "secret_refs"}`, "d.yaml", pod(web+"\n            - !Ref e", " []"), "d.yaml:10: the item of env is a node the file only computes"},
		{"a computed valueFrom", `{"read": "secret_refs"}`, "d.yaml", pod(env+" !Ref x", " []"), "d.yaml:11: the valueFrom is a node the file only computes"},
		{"a computed secretKeyRef", `{"read": "secret_refs"}`, "d.yaml", pod(env+"\n                secretKeyRef: !Ref x", " []"), "d.yaml:12: the secretKeyRef is a node the file only computes"},
		{"computed volumes", `{"read": "secret_refs"}`, "d.yaml", pod(" []", " !Ref v"), "d.yaml: the object at line 1 holds the value \"v\" at spec.template.spec.volumes (line 8)"},
		{"a computed volume", `{"read": "secret_refs"}`, "d.yaml", pod(" []", "\n        - !Ref v"), "d.yaml: the object at line 1 holds the value \"v\" at spec.template.spec.volumes (line 9)"},
		{"a computed secret volume", `{"read": "secret_refs"}`, "d.yaml", pod(" []", vol+"secret: !Ref s"), "d.yaml:10: the secret is a node the file only computes"},
		{"computed items", `{"read": "secret_refs"}`, "d.yaml", pod(" []", vol+"secret:\n            secretName: db\n            items: !Ref i"), "d.yaml:12: the items is a node the file only computes"},
		{"a computed item", `{"read": "secret_refs"}`, "d.yaml", pod(" []", vol+"secret:\n            secretName: db\n            items:\n              - !Ref i"), "d.yaml:13: the item of items is a node the file only computes"},
		{"a computed projected volume", `{"read": "secret_refs"}`, "d.yaml", pod(" []", vol+"projected: !Ref p"), "d.yaml:10: the projected is a node the file only computes"},
		{"computed sources", `{"read": "secret_refs"}`, "d.yaml", pod(" []", vol+"projected:\n            sources: !Ref s"), "d.yaml:11: the sources is a node the file only computes"},
		{"a computed secret source", `{"read": "secret_refs"}`, "d.yaml", pod(" []", vol+"projected:\n            sources:\n              - secret: !Ref s"), "d.yaml:12: the secret is a node the file only computes"},
		{"a container a tag makes of a mapping", `{"read": "secret_refs"}`, "d.yaml", pod(" [!Ref {name: web}]", " []"), "d.yaml:7: the item of containers is a node the file only computes"},
		{"an env entry a tag makes of a mapping", `{"read": "secret_refs"}`, "d.yaml", pod(web+" [!Ref {name: X}]", " []"), "d.yaml:9: the item of env is a node the file only computes"},
		{"a valueFrom a tag makes of a mapping", `{"read": "secret_refs"}`, "d.yaml", pod(env+" !Ref {}", " []"), "d.yaml:11: the valueFrom is a node the file only computes"},
		{"a secretKeyRef a tag makes of a mapping", `{"read": "secret_refs"}`, "d.yaml", pod(env+"\n                secretKeyRef: !Ref {name: db, key: password}", " []"), "d.yaml:12: the secretKeyRef is a node the file only computes"},
		{"a volume a tag makes of a mapping", `{"read": "secret_refs"}`, "d.yaml", pod(" []", " [!Ref {name: certs}]"), "d.yaml:8: the item of volumes is a node the file only computes"},
		{"a secret volume a tag makes of a mapping", `{"read": "secret_refs"}`, "d.yaml", pod(" []", vol+"secret: !Ref {secretName: tls}"), "d.yaml:10: the secret is a node the file only computes"},
		{"a projected volume a tag makes of a mapping", `{"read": "secret_refs"}`, "d.yaml", pod(" []", vol+"projected: !Ref {}"), "d.yaml:10: the projected is a node the file only computes"},
		{"a source a tag makes of a mapping", `{"read": "secret_refs"}`, "d.yaml", pod(" []", vol+"projected:\n            sources: [!Ref {}]"), "d.yaml:11: the item of sources is a node the file only computes"},
		{"a secret source a tag makes of a mapping", `{"read": "secret_refs"}`, "d.yaml", pod(" []", vol+"projected:\n            sources:\n              - secret: !Ref {name: db}"), "d.yaml:12: the secret is a node the file only computes"},
		{"an item a tag makes of a mapping", `{"read": "secret_refs"}`, "d.yaml", pod(" []", vol+"secret:\n            secretName: db\n            items: [!Ref {key: a}]"), "d.yaml:12: the item of items is a node the file only computes"},
	} {
		got := shown(ext.Extract(t, c.spec, accepttest.File(c.file, c.data)))
		if len(got) != 1 || !strings.HasPrefix(got[0], "error: ") || !strings.Contains(got[0], c.want) {
			t.Errorf("%s: got %q, want an error with %q", c.name, got, c.want)
		}
	}
}

// sops 3.13.3 loads a YAML file with yaml.v3 into values of any type and
// refuses a key that is no string, to encrypt and to decrypt, where
// errata's tree names a key by its text. So a SOPS file with a plain key
// yaml.v3 types, such as True, ~ or 0x10, is refused naming the line, and
// a key sops loads, such as yes or 1:20, is read as written. The rows are
// the 116 texts of the YAML reader's key corpus, each refused here exactly
// when sops refused it in a pod (sops.tsv); a file that is no SOPS file is
// a manifest, which Kubernetes loads otherwise, and is not refused for it.
// Planted breaks: sopsTyped refusing no key; sopsTyped passing a !!null
// key; the refusal made before the file is known to be a SOPS file;
// sopsTyped refusing a merge key, or a key under !!binary or a tag
// yaml.v3 resolves to no type.
func TestAKeySopsRefusesIsRefused(t *testing.T) {
	meta := "sops:\n  age:\n    - recipient: age1x\n  lastmodified: \"2026-11-01T10:00:00Z\"\n"
	data, err := os.ReadFile("../../extract/yaml/testdata/keys/sops.tsv")
	if err != nil {
		t.Fatal(err)
	}
	rows, refused := 0, 0
	for line := range strings.Lines(string(data)) {
		f := strings.Split(strings.TrimSuffix(line, "\n"), "\t")
		if len(f) < 4 {
			continue
		}
		rows++
		got := shown(ext.Extract(t, `{"read": "keys"}`, accepttest.File("s.yaml", f[0]+": "+enc+"\n"+meta)))
		if strings.HasPrefix(f[1], "ERROR") {
			refused++
			if len(got) != 1 || !strings.HasPrefix(got[0], "error: s.yaml:1: sops cannot load the file: the key "+strconv.Quote(f[0])+" is a !!") {
				t.Errorf("the key %q, which sops refuses: got %q, want the refusal", f[0], got)
			}
			continue
		}
		if len(got) != 1 || !strings.HasSuffix(got[0], " ["+f[0]+"]") {
			t.Errorf("the key %q, which sops loads: got %q, want it read as written", f[0], got)
		}
	}
	if rows != 116 || refused != 70 {
		t.Fatalf("replayed %d rows of sops.tsv, %d refused; want 116 and 70", rows, refused)
	}
	same(t, "a manifest", ext.Extract(t, `{"read": "keys"}`, accepttest.File("s.yaml", "True: x\n")), "no value: none of the 1 files is a SOPS file or holds a SealedSecret")
	// sops 3.13.3 refused each of these in a pod too: the key in a nested
	// mapping, in a list, in the second document, an alias of a True
	// anchor, and 3 under the non-specific tag !, which yaml.v3 loads as
	// the int 3, and 3 under !!float. It loaded a !!binary key as its
	// decoded bytes, as errata names it, a key under a local tag or one
	// yaml.v3 does not know as its text, and a merge key as the key <<, so
	// the key is not what refuses those files.
	for data, want := range map[string]string{
		"a:\n  True: " + enc + "\n" + meta:                     `error: s.yaml:2: sops cannot load the file: the key "True" is a !!bool`,
		"a:\n  - True: " + enc + "\n" + meta:                   `error: s.yaml:2: sops cannot load the file: the key "True" is a !!bool`,
		"a: " + enc + "\n" + meta + "---\nTrue: " + enc + "\n": `error: s.yaml:7: sops cannot load the file: the key "True" is a !!bool`,
		"a: &t True\n*t : " + enc + "\n" + meta:                `error: s.yaml:2: sops cannot load the file: the key "True" is a !!bool`,
		"! 3: " + enc + "\n" + meta:                            `error: s.yaml:1: sops cannot load the file: the key "3" is a !!int`,
		"b: &m\n  k: " + enc + "\nc:\n  <<: *m\n" + meta:       "",
		"!!float 3: " + enc + "\n" + meta:                      `error: s.yaml:1: sops cannot load the file: the key "3" is a !!float`,
		"!!binary aGVsbG8=: " + enc + "\n" + meta:              "",
		"!!foo bar: " + enc + "\n" + meta:                      "",
		"!custom foo: " + enc + "\n" + meta:                    "",
	} {
		got := shown(ext.Extract(t, `{"read": "keys"}`, accepttest.File("s.yaml", data)))
		if keyed := len(got) == 1 && strings.Contains(got[0], "sops cannot load the file: the key"); keyed != (want != "") || keyed && !strings.HasPrefix(got[0], want) {
			t.Errorf("%q: got %q, want %q", data, got, want)
		}
	}
}

// A node the file only computes where a reference may stand makes the
// read of references an error, whatever its shape: a tag errata does not
// know on a scalar, a mapping or a list may hide a reference, or add the
// key that makes one, so reading none would pass the ready-made rule's
// allow_empty. Each position of the walk is tried with each shape, as the
// only place in the Deployment where a reference may be. A pod spec the
// file only computes is core/workload's, and not tried here. The plugin's
// end to end test keeps two of these through the built binary. Planted
// breaks: opaque passing a tagged mapping, which passed valueFrom: !Ref {}
// and six other probes; opaqueList passing a tagged list.
func TestATaggedNodeWhereAReferenceMayBeIsRefused(t *testing.T) {
	pod := "apiVersion: apps/v1\nkind: Deployment\nmetadata:\n  name: api\nspec:\n  template:\n    spec:\n"
	web := "      containers:\n        - name: web\n          env:\n"
	from := web + "            - name: A\n              valueFrom:"
	vol := "      volumes:\n        - name: v\n"
	items := "            secretName: tls\n            items:"
	source := vol + "          projected:\n            sources:\n              - secret:\n                  name: tls\n                  items:"
	for _, at := range []string{
		"      containers: %s\n",
		"      containers:\n        - %s\n",
		"      initContainers:\n        - %s\n",
		"      ephemeralContainers: %s\n",
		"      containers:\n        - name: web\n          env: %s\n",
		web + "            - %s\n",
		from + " %s\n",
		from + "\n                secretKeyRef: %s\n",
		"      volumes: %s\n",
		"      volumes:\n        - %s\n",
		vol + "          secret: %s\n",
		vol + "          secret:\n" + items + " %s\n",
		vol + "          secret:\n" + items + "\n              - %s\n",
		vol + "          projected: %s\n",
		vol + "          projected:\n            sources: %s\n",
		vol + "          projected:\n            sources:\n              - %s\n",
		vol + "          projected:\n            sources:\n              - secret: %s\n",
		source + " %s\n",
		source + "\n                    - %s\n",
	} {
		for _, tagged := range []string{"!Ref x", "!Ref {}", "!Ref {key: password}", "!Ref []"} {
			r := ext.Extract(t, `{"read": "secret_refs"}`, accepttest.File("api.yaml", pod+fmt.Sprintf(at, tagged)))
			if r.Error == nil || !strings.Contains(*r.Error, "only computes") {
				t.Errorf("%q at %q: %v, want the read refused", tagged, at, shown(r))
			}
		}
	}
}

// The plugin holds its work and its values to the entry's max_bytes: a
// dotenv or INI file of more lines than one for every 8 bytes is refused
// before it is read, as are values past max_bytes in all. Planted breaks:
// checkFlat without its line count; add without its byte count.
func TestTheWorkIsBoundedByMaxBytes(t *testing.T) {
	long := strings.Repeat("A=\n", 100)
	same(t, "lines", ext.Within(200).Extract(t, `{"read": "keys"}`, accepttest.File("a.env", long)),
		"error: a.env: the file has 101 lines, over the limit of 25, one for every 8 bytes of max_bytes; set max_bytes: higher to read a file this long")
	key := strings.Repeat("k", 36) + "_unencrypted"
	var many strings.Builder
	for i := range 6 {
		many.WriteString(key + strconv.Itoa(i) + "=\n")
	}
	same(t, "values", ext.Within(400).Extract(t, `{"read": "keys"}`, accepttest.File("a.env", many.String()+"sops_age__list_0__map_recipient=a\nsops_lastmodified=2026-11-01T10:00:00Z\n")),
		"error: a.env:5: the values hold more than 400 bytes in all, the entry's max_bytes; narrow the files or the read, or set max_bytes: higher")
}

// Which values sops holds encrypted follows the file's one rule, as
// shouldBeEncrypted reads it: a value the rule leaves plain is literal, one
// it encrypts and that is written as sops writes ciphertext is not, and
// with a rule by comment, which the kind does not read, every plain value
// is not literal. Null and the empty string sops decrypts to themselves.
// Planted breaks, each its row's: encrypts reading encrypted_suffix as
// unencrypted_suffix; matches reading the last key alone, which passed a
// plain value under data; byComment returning false; mark refusing an
// empty string; unencrypted_suffix read on the last key alone (R6), which
// refused the plain value under db_unencrypted.
func TestWhichValuesSopsEncrypts(t *testing.T) {
	head := "sops:\n  age: [{recipient: age1x}]\n  lastmodified: \"2026-11-01T10:00:00Z\"\n"
	for _, c := range []struct {
		name, data string
		want       []string
	}{
		{"encrypted_suffix", "a_secret: " + enc + "\nb: plain\n" + head + "  encrypted_suffix: _secret\n",
			[]string{"a.yaml:1~=ENC[AES256_GCM]", "a.yaml:2=plain"}},
		{"unencrypted_regex", "pub_key: plain\npriv: " + enc + "\n" + head + "  unencrypted_regex: ^pub\n",
			[]string{"a.yaml:1=plain", "a.yaml:2~=ENC[AES256_GCM]"}},
		{"a regex that does not compile", "a: plain\n" + head + "  unencrypted_regex: \"(\"\n",
			[]string{"error: a.yaml:1: sops cannot decrypt the file: the value at \"a\" is written plain, and the file's unencrypted_regex \"(\" has sops encrypt it"}},
		{"a rule by comment", "a: plain\nb: " + enc + "\n" + head + "  encrypted_comment_regex: sops:enc\n",
			[]string{"a.yaml:1~=plain", "a.yaml:2~=ENC[AES256_GCM]"}},
		{"null and empty", "a: null\nb: \"\"\nc: " + enc + "\n" + head,
			[]string{"a.yaml:1=null", "a.yaml:2=", "a.yaml:3~=ENC[AES256_GCM]"}},
		{"a value under a tag the rule leaves plain", "a_unencrypted: !vault x\n" + head, []string{"a.yaml:1~=x"}},
	} {
		same(t, c.name, ext.Extract(t, `{"read": "values", "path": "[*]"}`, accepttest.File("a.yaml", c.data)), c.want...)
	}
	parent := "data:\n  x: plain\nkind: Secret\n" + head + "  encrypted_regex: ^data$\n"
	same(t, "encrypted_regex on a parent key", ext.Extract(t, `{"read": "values", "path": "data.x"}`, accepttest.File("a.yaml", parent)),
		`error: a.yaml:2: sops cannot decrypt the file: the value at "data:x" is written plain, and the file's encrypted_regex "^data$" has sops encrypt it`)
	under := "db_unencrypted:\n  host: x\n" + head
	same(t, "a plain value under a parent key the rule leaves plain", ext.Extract(t, `{"read": "values", "path": "db_unencrypted.host"}`, accepttest.File("a.yaml", under)), "a.yaml:2=x")
	items := "a:\n  - " + enc + "\n  - " + enc + "\nb: x\n" + head + "  encrypted_regex: ^a$\n"
	same(t, "items of a list", ext.Extract(t, `{"read": "values", "path": "a[*]"}`, accepttest.File("a.yaml", items)), "a.yaml:2~=ENC[AES256_GCM]", "a.yaml:3~=ENC[AES256_GCM]")
}

// The master keys a SOPS file names, as sops writes each: the keys at the
// top of its metadata when one is there, else each key group's in turn,
// with the group as the value's condition; an Azure or Vault key by the
// fields sops joins. A key group with no key is one sops loads. Planted
// breaks: metaRecipients reading the groups beside keys at the top;
// azure_kv's join leaving out the version; readKey placing a key at its
// entry's line, not its name's; metaRecipients refusing key_groups: [{}].
func TestMasterKeysAsSopsNamesThem(t *testing.T) {
	groups := `{"a": "` + enc + `", "sops": {"lastmodified": "2026-11-01T10:00:00Z", "key_groups": [
  {"age": [{"recipient": "age1a"}], "pgp": [{"fp": "AAAA", "created_at": "2026-11-01T10:00:00Z"}]},
  {"azure_kv": [{"vault_url": "https://v.vault.azure.net", "name": "k", "version": "1", "created_at": "2026-11-01T10:00:00Z"}],
   "hc_vault": [{"vault_address": "https://vault:8200", "engine_path": "sops", "key_name": "k", "created_at": "2026-11-01T10:00:00Z"}]}
]}}`
	same(t, "key groups", ext.Extract(t, `{"read": "recipients"}`, accepttest.File("g.json", groups)),
		"g.json:2=age1a [age] {key_groups[0]}", "g.json:2=AAAA [pgp] {key_groups[0]}",
		"g.json:3=https://v.vault.azure.net/keys/k/1 [azure_kv] {key_groups[1]}",
		"g.json:4=https://vault:8200/v1/sops/keys/k [hc_vault] {key_groups[1]}")
	top := strings.Replace(groups, `"key_groups"`, `"gcp_kms": [{"resource_id": "projects/p/locations/l/keyRings/r/cryptoKeys/k", "created_at": "2026-11-01T10:00:00Z"}], "key_groups"`, 1)
	same(t, "keys at the top win", ext.Extract(t, `{"read": "recipients"}`, accepttest.File("g.json", top)),
		"g.json:1=projects/p/locations/l/keyRings/r/cryptoKeys/k [gcp_kms]")
	split := "a: " + enc + "\nsops:\n  lastmodified: \"2026-11-01T10:00:00Z\"\n  hckms:\n    - created_at: \"2026-11-01T10:00:00Z\"\n      key_id: kid\n"
	same(t, "the line of the key's name", ext.Extract(t, `{"read": "recipients"}`, accepttest.File("a.yaml", split)), "a.yaml:6=kid [hckms]")
	empty := "a: " + enc + "\nsops:\n  lastmodified: \"2026-11-01T10:00:00Z\"\n  key_groups: [{}]\n"
	same(t, "a key group with no key", ext.Extract(t, `{"read": "keys"}`, accepttest.File("a.yaml", empty)), "a.yaml:1=a [a]")
}

// The INI reader takes a file as gopkg.in/ini.v1 reads it for sops: keys
// before any section in DEFAULT, a value cut at # or ;, the quotes around
// a whole value taken off, : as well as =, and a section named again when
// the first holds no key, as sops writes [DEFAULT]. A dotenv value's \n
// is a line break, and a CR before the LF stays in the value. Planted
// breaks: iniValue keeping the comment; surrounded taking off quotes that
// are not whole; readINI refusing an empty DEFAULT named again; readDotenv
// trimming the CR.
func TestFlatFilesAsSopsReadsThem(t *testing.T) {
	iniMeta := "[sops]\nage__list_0__map_recipient = age1x\nlastmodified = 2026-11-01T10:00:00Z\n"
	ini := "top_unencrypted = 1\n[DEFAULT]\n[a]\nb_unencrypted = x ; note\nc_unencrypted: 'q'\nd_unencrypted = \"x\"y\"\n" + iniMeta
	same(t, "INI", ext.Extract(t, `{"read": "keys"}`, accepttest.File("a.ini", ini)), "error: a.ini:2: the section [DEFAULT] is written again, first on line 1, and sops keeps both")
	ini = "[DEFAULT]\ntop_unencrypted = 1\n[a]\nb_unencrypted = x ; note\nc_unencrypted: 'q'\nd_unencrypted = \"x\"y\"\n" + iniMeta
	same(t, "INI values", ext.Extract(t, `{"read": "values", "path": "[*][*]"}`, accepttest.File("a.ini", ini)),
		"a.ini:2=1", "a.ini:4=x", "a.ini:5=q", "a.ini:6=\"x\"y\"")
	same(t, "INI keys", ext.Extract(t, `{"read": "keys"}`, accepttest.File("a.ini", ini)),
		"a.ini:2=DEFAULT.top_unencrypted [top_unencrypted]", "a.ini:4=a.b_unencrypted [b_unencrypted]",
		"a.ini:5=a.c_unencrypted [c_unencrypted]", "a.ini:6=a.d_unencrypted [d_unencrypted]")
	env := "A_unencrypted=two\\nlines\r\nsops_age__list_0__map_recipient=age1x\nsops_lastmodified=2026-11-01T10:00:00Z\n"
	same(t, "dotenv", ext.Extract(t, `{"read": "values", "path": "A_unencrypted"}`, accepttest.File("a.env", env)), "a.env:1=two\nlines\r")
}

// No ciphertext reaches a reply, whichever read asks: a value sops
// encrypted is read as ENC[AES256_GCM], in a value, a Secret's name and a
// condition alike, and a value of a SealedSecret's encryptedData as
// <sealed>. Planted breaks: markValue keeping the ciphertext as the text;
// hideSealed keeping it.
func TestNoCiphertextReachesTheReply(t *testing.T) {
	everything := strings.NewReplacer("name: db", "name: "+enc, "namespace: prod", "namespace: "+enc).Replace(sopsSecret)
	everything = strings.Replace(everything, "encrypted_regex: ^(data|stringData)$", "encrypted_regex: ^(data|stringData|name|namespace)$", 1)
	pods := strings.NewReplacer("name: api", "name: "+enc, "namespace: prod", "namespace: "+enc).Replace(deployment)
	pods += "sops:\n  age: [{recipient: age1x}]\n  lastmodified: \"2026-11-01T10:00:00Z\"\n  encrypted_regex: ^metadata$\n"
	for _, f := range []struct{ name, data string }{
		{"db.yaml", everything}, {"d.yaml", pods}, {"app.json", sopsJSON}, {"app.env", sopsEnv}, {"app.ini", sopsINI}, {"s.yaml", sealed},
	} {
		for _, spec := range append(fuzzReads, `{"read": "values", "path": "stringData.password"}`, `{"read": "values", "path": "spec.encryptedData[*]"}`) {
			got := strings.Join(shown(ext.Extract(t, spec, accepttest.File(f.name, f.data))), "\n")
			if strings.Contains(got, "data:") || strings.Contains(got, "AgB") {
				t.Errorf("%s, %s: the reply holds ciphertext:\n%s", f.name, spec, got)
			}
		}
	}
	same(t, "a SOPS value", ext.Extract(t, `{"read": "values", "path": "stringData.password"}`, accepttest.File("db.yaml", everything)), "db.yaml:8~=ENC[AES256_GCM]")
	same(t, "a SOPS Secret's name", ext.Extract(t, `{"read": "secret_keys", "name": "db"}`, accepttest.File("db.yaml", everything)),
		"db.yaml:11~=ENC[AES256_GCM]/ENC[AES256_GCM]/ca.crt [ca.crt] {Secret}", "db.yaml:8~=ENC[AES256_GCM]/ENC[AES256_GCM]/password [password] {Secret}",
		"db.yaml:9~=ENC[AES256_GCM]/ENC[AES256_GCM]/user [user] {Secret}")
	same(t, "a SOPS workload's name", ext.Extract(t, `{"read": "secret_refs", "name": "tls"}`, accepttest.File("d.yaml", pods)),
		`d.yaml:36~=ENC[AES256_GCM]/tls/tls.crt [tls.crt] {Deployment "ENC[AES256_GCM]/ENC[AES256_GCM]" volume "certs"}`)
	same(t, "a sealed value", ext.Extract(t, `{"read": "values", "path": "spec.encryptedData[*]"}`, accepttest.File("s.yaml", sealed)),
		`s.yaml:10~=<sealed> {SealedSecret "prod/db"}`, `s.yaml:11~=<sealed> {SealedSecret "prod/db"}`)
}

// The plugin reads a time in UTC, never in the machine's zone: time.Parse
// looks a numeric offset up in time.Local, which reads $TZ and opens
// /etc/localtime, and the plugin opens no file. With Local set to a zone
// of that offset, Parse would return a time in Local. Planted break:
// parseTime calling time.Parse.
func TestATimeIsReadWithoutTheMachinesZone(t *testing.T) {
	saved := time.Local
	t.Cleanup(func() { time.Local = saved })
	time.Local = time.FixedZone("here", 2*60*60)
	got, err := parseTime("2026-11-01T10:00:00+02:00")
	if err != nil || got.Location() == time.Local {
		t.Fatalf("got %v in %v, %v; want the time in a zone of its own offset, not Local", got, got.Location(), err)
	}
}
