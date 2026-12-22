package openapi

import (
	"strings"
	"testing"

	"github.com/f-klement/errata/internal/plugin/accepttest"
	"github.com/f-klement/errata/internal/plugin/wire"
)

// petstore is an OpenAPI 3.0 document in YAML whose path item, parameter
// and response come through $refs into the same file and into files
// beside it.
const petstore = `openapi: 3.0.3
info:
  title: Pets
  version: "1.0"
servers:
  - url: https://{env}.example.com:{port}/v1
    variables:
      env:
        default: api
        enum: [api, staging]
      port:
        default: "8443"
  - url: /relative
paths:
  /pets:
    get:
      operationId: listPets
      parameters:
        - $ref: '#/components/parameters/Limit'
      responses:
        "200":
          $ref: 'responses.yaml#/Pets'
  /pets/{id}:
    $ref: 'paths/pet.yaml'
  x-internal:
    get:
      operationId: hidden
components:
  parameters:
    Limit:
      name: limit
      in: query
`

// responsesYAML is the file the 200 response's $ref names.
const responsesYAML = `Pets:
  description: the pets
  content:
    application/json:
      schema:
        $ref: 'schemas/pet.json#/definitions/Pet'
`

// petItem is the Path Item the second path's $ref names, in a directory
// of its own, whose own $ref is relative to it.
const petItem = `servers:
  - url: https://pets.example.com
get:
  operationId: showPet
  responses:
    "200":
      $ref: '../responses.yaml#/Pets'
delete:
  operationId: deletePet
  servers:
    - url: http://admin.example.com:8080
`

// petSchema is a JSON file of schemas.
const petSchema = `{
  "definitions": {
    "Pet": {
      "type": "object",
      "properties": {
        "id": {"type": "integer"},
        "tag": {"$ref": "#/definitions/Tag"}
      }
    },
    "Tag": {"type": "string", "example": {"$ref": "not followed"}}
  }
}
`

// petstoreFiles are the files of the petstore.
func petstoreFiles() []wire.File {
	return []wire.File{
		accepttest.File("api/openapi.yaml", petstore), accepttest.File("api/responses.yaml", responsesYAML),
		accepttest.File("api/paths/pet.yaml", petItem), accepttest.File("api/schemas/pet.json", petSchema),
	}
}

// The ticket's example and the three selectors read the petstore: each
// value at the line it is written on, in the file that writes it, a value
// a $ref leads to at its own line, not the $ref's. Planted breaks: arrive
// keeping the $ref's place; target resolving against the document's
// directory instead of the referring file's.
func TestThePetstoreReadsAsItsToolsReadIt(t *testing.T) {
	files := petstoreFiles()
	same(t, ext.Extract(t, `{"path": "servers[*].url"}`, files...),
		"api/openapi.yaml:6=https://{env}.example.com:{port}/v1 (not literal) key url when servers[0].url",
		"api/openapi.yaml:13=/relative key url when servers[1].url")
	same(t, ext.Extract(t, `{"select": "server_urls"}`, files...),
		"api/openapi.yaml:6=https://api.example.com:8443/v1 key servers[0]",
		"api/openapi.yaml:13=/relative key servers[1]",
		"api/paths/pet.yaml:2=https://pets.example.com key paths[\"/pets/{id}\"].servers[0]",
		"api/paths/pet.yaml:11=http://admin.example.com:8080 key paths[\"/pets/{id}\"].delete.servers[0]")
	same(t, ext.Extract(t, `{"select": "paths"}`, files...),
		"api/openapi.yaml:15=/pets key paths[\"/pets\"]",
		"api/openapi.yaml:23=/pets/{id} key paths[\"/pets/{id}\"]")
	same(t, ext.Extract(t, `{"select": "operation_ids"}`, files...),
		"api/openapi.yaml:17=listPets key paths[\"/pets\"].get",
		"api/paths/pet.yaml:4=showPet key paths[\"/pets/{id}\"].get",
		"api/paths/pet.yaml:9=deletePet key paths[\"/pets/{id}\"].delete")
	same(t, ext.Extract(t, `{"path": "paths['/pets'].get.parameters[0].name"}`, files...),
		"api/openapi.yaml:31=limit key name")
	same(t, ext.Extract(t, `{"path": "paths['/pets/{id}'].get.responses['200'].content['application/json'].schema.properties.tag.type"}`, files...),
		"api/schemas/pet.json:10=string key type")
	same(t, ext.Extract(t, `{"path": "paths[*].get.operationId"}`, files...),
		"api/openapi.yaml:17=listPets key operationId when paths[\"/pets\"].get.operationId",
		"api/paths/pet.yaml:4=showPet key operationId when paths[\"/pets/{id}\"].get.operationId",
		"api/openapi.yaml:27=hidden key operationId when paths.x-internal.get.operationId")
}

// A path that selects nothing says so, naming the path; one that ends at
// a mapping or a list refuses, since neither holds a value to compare.
// Planted break: add taking a mapping's line as a value.
func TestAPathThatSelectsNoValue(t *testing.T) {
	files := petstoreFiles()
	same(t, ext.Extract(t, `{"path": "info.contact.email"}`, files...), "no value: nothing in the 4 files matches the path info.contact.email")
	same(t, ext.Extract(t, `{"path": "servers.url"}`, files...), "no value: nothing in the 4 files matches the path servers.url")
	same(t, ext.Extract(t, `{"path": "info[0]"}`, files...), "no value: nothing in the 4 files matches the path info[0]")
	same(t, ext.Extract(t, `{"path": "info.title[*]"}`, files...), "no value: nothing in the 4 files matches the path info.title[*]")
	failsWith(t, ext.Extract(t, `{"path": "info"}`, files...), "api/openapi.yaml:3: the path ends at a mapping, which holds no value to compare")
	failsWith(t, ext.Extract(t, `{"path": "servers"}`, files...), "api/openapi.yaml:6: the path ends at a list")
}

// doc is an OpenAPI 3.1 document with body below its info.
func doc(body string) string {
	return "openapi: 3.1.0\ninfo: {title: t, version: v}\n" + body
}

// A $ref the plugin cannot follow makes the rule unknown, naming the
// $ref and why: remote, outside the repository (an absolute path before
// one that names a directory), a file the entry does not send, a pointer
// to nothing, an anchor, a loop, one the tools read apart, an empty one,
// which json-schema-ref-parser and kin-openapi read as no $ref, and one
// that names a directory, whose trailing / or dot segment RFC 3986 keeps.
// Planted breaks: remote passing a scheme; target passing a path with ..;
// target taking an absolute path that names a directory for a directory;
// mayFollow passing a $ref beside other keys; point passing through a
// $ref on its way; follow passing an empty $ref; namesDirectory passing a
// last segment that is a dot.
func TestARefThePluginCannotFollowIsUnknown(t *testing.T) {
	path := `{"path": "paths['/a'].get.operationId"}`
	for ref, want := range map[string]string{
		"https://example.com/a.yaml":     `openapi.yaml:5: the $ref "https://example.com/a.yaml" is remote; the plugin reads no network`,
		"//example.com/a.yaml":           "is remote",
		"urn:uuid:1#/x":                  "is remote",
		"../outside.yaml":                `openapi.yaml:5: the $ref "../outside.yaml": the path "../outside.yaml" names a file outside the repository, which errata never reads`,
		"sub/../../outside.yaml":         `the path "sub/../../outside.yaml" names a file outside the repository`,
		"/etc/a.yaml":                    `the $ref "/etc/a.yaml": the path "/etc/a.yaml" names a file outside the repository, which errata never reads`,
		"/etc/":                          `the path "/etc/" names a file outside the repository`,
		"other.yaml#/a":                  `openapi.yaml:5: the $ref "other.yaml#/a" names other.yaml, which the entry does not send; add it to files`,
		"#/components/pathItems/missing": `names nothing: no "missing" at line 8 in openapi.yaml`,
		"#/components/pathItems/A/get/0": `names nothing: no "0" at line 10 in openapi.yaml`,
		"#Pet":                           "names an anchor, which the plugin does not resolve",
		"#/components/pathItems/Loop":    "is one of $refs that lead back to it",
		"#/components/pathItems/Via/get": "passes the $ref at openapi.yaml:14 on its way",
		"#/components/pathItems/A~2":     `holds the token "A~2", in which a ~ starts no ~0 or ~1`,
		"#/components/pathItems/%zz":     "holds a % that starts no escape of two hex digits",
		"a.yaml?x=1":                     "holds a ? or a \\",
		`a\b.yaml`:                       "holds a ? or a \\",
		"":                               `openapi.yaml:5: the $ref "" is empty`,
		"a.yaml/":                        "names a directory",
		"a.yaml/.":                       "names a directory",
		"sub/..":                         "names a directory",
	} {
		d := doc("paths:\n  /a:\n    $ref: '" + strings.ReplaceAll(ref, "'", "''") + "'\ncomponents:\n  pathItems:\n    A:\n      get:\n        operationId: a\n    Loop:\n      $ref: '#/components/pathItems/Loop'\n    Via:\n      $ref: '#/components/pathItems/A'\n")
		got := ext.Extract(t, path, accepttest.File("openapi.yaml", d))
		if got.Error == nil || !strings.Contains(*got.Error, want) {
			t.Errorf("%s: got %q, want an error with %q", ref, shown(got), want)
		}
	}
	d := doc("paths:\n  /a:\n    summary: s\n    $ref: '#/components/pathItems/A'\ncomponents:\n  pathItems:\n    A:\n      get:\n        operationId: a\n")
	failsWith(t, ext.Extract(t, path, accepttest.File("openapi.yaml", d)), `openapi.yaml:6: the $ref "#/components/pathItems/A" stands beside the key "summary"`)
	failsWith(t, ext.Extract(t, path, accepttest.File("openapi.yaml", doc("paths:\n  /a:\n    $ref: 7\n"))), "openapi.yaml:5: a $ref is no string")
}

// A $ref resolves as a URI reference against the file it stands in, its
// %XX escapes read, and its fragment as a JSON Pointer whose ~1 is a /
// and ~0 a ~, its %XX read first, as a URI's fragment is. Planted breaks:
// unescapePointer reading ~0 as /; follow taking the fragment
// without its escapes.
func TestARefResolvesAsAURIAndAJSONPointer(t *testing.T) {
	base := doc("paths:\n  /a:\n    get:\n      operationId: a\n  /a~b/{id}:\n    get:\n      operationId: b\n")
	for ref, want := range map[string]string{
		"#/paths/~1a/get/operationId":                    "openapi.yaml:6=a key x-v",
		"#/paths/~1a~0b~1%7Bid%7D/get/operationId":       "openapi.yaml:9=b key x-v",
		"./openapi.yaml#/paths/~1a/get/operationId":      "openapi.yaml:6=a key x-v",
		"sub/../openapi.yaml#/paths/~1a/get/operationId": "openapi.yaml:6=a key x-v",
		"open%61pi.yaml#/paths/~1a/get/operationId":      "openapi.yaml:6=a key x-v",
		"#/info/title": "openapi.yaml:2=t key x-v",
	} {
		got := ext.Extract(t, `{"path": "info.x-v"}`, accepttest.File("openapi.yaml", strings.Replace(base, "info: {title: t, version: v}", "info: {title: t, version: v, x-v: {$ref: '"+ref+"'}}", 1)))
		// x-v is an extension, so its $ref is data: the read refuses.
		if got.Error == nil || !strings.Contains(*got.Error, "stands in data") {
			t.Errorf("%s under an extension: got %q", ref, shown(got))
		}
		got = ext.Extract(t, `{"path": "components.schemas.S.properties.p.allOf[0]"}`, accepttest.File("openapi.yaml", base+"components:\n  schemas:\n    S:\n      properties:\n        p:\n          allOf:\n            - $ref: '"+ref+"'\n"))
		if g := shown(got); len(g) != 1 || g[0] != strings.Replace(want, " key x-v", "", 1) {
			t.Errorf("%s: got %q, want %q", ref, g, strings.Replace(want, " key x-v", "", 1))
		}
	}
}

// A $ref is followed where OpenAPI's types allow one, and refuses where a
// resolver of every $ref and a reader of the types read it apart: in an
// example, a default, an enum, a const, an extension and an Example's
// value; among names; and below a 3.1 schema's $id. An Example the
// examples of a media type name through a $ref is followed. A property
// called default or example is a schema. Planted breaks: childRole
// keeping data below a name; childRole making the members of examples
// data in 3.x.
func TestARefIsFollowedWhereTheTypesAllowOne(t *testing.T) {
	d := doc(`components:
  schemas:
    S:
      properties:
        default:
          $ref: '#/components/schemas/T'
        example:
          $ref: '#/components/schemas/T'
      example:
        $ref: '#/components/schemas/T'
      enum:
        - $ref: '#/components/schemas/T'
    T:
      type: string
    I:
      $id: https://example.com/i
      properties:
        p:
          $ref: '#/components/schemas/T'
    N:
      properties:
        $ref: '#/components/schemas/T'
  responses:
    default:
      $ref: '#/components/responses/R'
    R:
      description: r
  examples:
    E:
      $ref: '#/components/examples/F'
    F:
      value:
        $ref: '#/components/schemas/T'
      summary: f
`)
	f := accepttest.File("openapi.yaml", d)
	same(t, ext.Extract(t, `{"path": "components.schemas.S.properties.default.type"}`, f), "openapi.yaml:16=string key type")
	same(t, ext.Extract(t, `{"path": "components.schemas.S.properties.example.type"}`, f), "openapi.yaml:16=string key type")
	same(t, ext.Extract(t, `{"path": "components.responses.default.description"}`, f), "openapi.yaml:29=r key description")
	same(t, ext.Extract(t, `{"path": "components.examples.E.summary"}`, f), "openapi.yaml:36=f key summary")
	for path, want := range map[string]string{
		"components.schemas.S.example.type":      "openapi.yaml:12: the $ref \"#/components/schemas/T\" stands in data",
		"components.schemas.S.enum[0].type":      "openapi.yaml:14: the $ref \"#/components/schemas/T\" stands in data",
		"components.examples.E.value.type":       "openapi.yaml:35: the $ref \"#/components/schemas/T\" stands in data",
		"components.schemas.I.properties.p.type": "openapi.yaml:21: the $ref \"#/components/schemas/T\" stands below a schema's $id",
		"components.schemas.N.properties.type":   "openapi.yaml:24: the $ref \"#/components/schemas/T\" stands among names",
	} {
		failsWith(t, ext.Extract(t, `{"path": "`+path+`"}`, f), want)
	}
}

// A Link's parameters and requestBody and a 3.2 Example's dataValue are
// typed Any, so a $ref in them is data, as in an Example's value: a
// reader of OpenAPI's types keeps it, and a resolver of every $ref
// follows it. A Link the links name through a $ref is still a Link.
// Planted breaks: dataKey leaving a Link's requestBody typed; dataKey
// leaving dataValue typed.
func TestALinksAndAnExamplesAnyIsData(t *testing.T) {
	x := accepttest.File("x.yaml", "title: t\n")
	d := "openapi: 3.2.0\ninfo: {title: t, version: v}\ncomponents:\n  links:\n    L:\n      operationId: a\n      requestBody:\n        $ref: 'x.yaml'\n      parameters:\n        p:\n          $ref: 'x.yaml'\n    M:\n      $ref: '#/components/links/L'\n  examples:\n    E:\n      dataValue:\n        $ref: 'x.yaml'\n"
	for _, path := range []string{"components.links.L.requestBody.title", "components.links.L.parameters.p.title", "components.links.M.requestBody.title", "components.examples.E.dataValue.title"} {
		failsWith(t, ext.Extract(t, `{"path": "`+path+`"}`, accepttest.File("o.yaml", d), x), "stands in data")
	}
	same(t, ext.Extract(t, `{"path": "components.links.L.operationId"}`, accepttest.File("o.yaml", d), x), "o.yaml:6=a key operationId")
}

// The path walk refuses a $ref where OpenAPI's types allow none, as the
// selectors do, from one record of the positions (shapes): on a server,
// info, an operation, a server variable, a Link's server and, before
// 3.2, a media type. Where the types allow one, as for a parameter, a
// response, a request body, a 3.2 media type or a Swagger parameter, the
// walk follows it. Planted breaks: mayFollow passing a kind with no $ref;
// noRef passing a media type in 3.1; childKind leaving a Path Item's
// methods unknown.
func TestThePathRefusesARefWhereTheSelectorsDo(t *testing.T) {
	x := accepttest.File("x.yaml", "url: https://a.example\ntitle: t\noperationId: a\n")
	content := "paths:\n  /a:\n    get:\n      responses:\n        '200':\n          content:\n            application/json:\n              $ref: 'x.yaml'\n"
	for body, path := range map[string]string{
		"servers:\n  - $ref: 'x.yaml'\n":                  "servers[0].url",
		"info:\n  $ref: 'x.yaml'\n":                       "info.title",
		"paths:\n  /a:\n    get:\n      $ref: 'x.yaml'\n": "paths['/a'].get.operationId",
		"servers:\n  - url: 'https://{v}'\n    variables:\n      v:\n        $ref: 'x.yaml'\n": "servers[0].variables.v.title",
		"components:\n  links:\n    L:\n      server:\n        $ref: 'x.yaml'\n":               "components.links.L.server.url",
		content: "paths['/a'].get.responses['200'].content['application/json'].title",
	} {
		failsWith(t, ext.Extract(t, `{"path": "`+path+`"}`, accepttest.File("o.yaml", "openapi: 3.1.0\n"+body), x), "stands where OpenAPI allows no $ref")
	}
	failsWith(t, ext.Extract(t, `{"select": "server_urls"}`, accepttest.File("o.yaml", "openapi: 3.1.0\nservers:\n  - $ref: 'x.yaml'\n"), x), "stands where OpenAPI allows no $ref")
	same(t, ext.Extract(t, `{"path": "paths['/a'].get.responses['200'].content['application/json'].title"}`, accepttest.File("o.yaml", "openapi: 3.2.0\n"+content), x), "x.yaml:2=t key title")
	follows := "openapi: 3.1.0\npaths:\n  /a:\n    get:\n      parameters:\n        - $ref: 'x.yaml'\n      requestBody:\n        $ref: 'x.yaml'\n      responses:\n        '200':\n          $ref: 'x.yaml'\ncomponents:\n  links:\n    L:\n      $ref: 'x.yaml'\n"
	for _, path := range []string{"paths['/a'].get.parameters[0].title", "paths['/a'].get.requestBody.title", "paths['/a'].get.responses['200'].title", "components.links.L.title"} {
		same(t, ext.Extract(t, `{"path": "`+path+`"}`, accepttest.File("o.yaml", follows), x), "x.yaml:2=t key title")
	}
	sw := "swagger: '2.0'\npaths:\n  /a:\n    get:\n      parameters:\n        - $ref: 'x.yaml'\n    put:\n      $ref: 'x.yaml'\n"
	same(t, ext.Extract(t, `{"path": "paths['/a'].get.parameters[0].title"}`, accepttest.File("s.yaml", sw), x), "x.yaml:2=t key title")
	failsWith(t, ext.Extract(t, `{"path": "paths['/a'].put.operationId"}`, accepttest.File("s.yaml", sw), x), "stands where OpenAPI allows no $ref")
}

// The table names the positions where the types allow no $ref and the
// walk once followed one: the top's security, a Media Type's encoding,
// 3.2's prefixEncoding and itemEncoding, a Security Scheme's flows, the
// webhooks and pathItems of 3.0, which defines neither, the members of
// 3.2's additionalOperations before 3.2, and in Swagger a Response's
// headers, securityDefinitions, a Parameter's items, also where the top's
// parameters and responses hold them, and the OpenAPI 3 fields servers,
// requestBody, callbacks and additionalOperations. Beside them a Header,
// a Security Scheme, a Swagger Response, 3.1's Path Items and 3.2's
// additional operations may still be a $ref. Planted breaks, twelve:
// the top's security left unknown; childKind leaving encoding unknown;
// the Encoding Object not closed; childKind giving a member its kind
// before the version that defines it; the Swagger Response's headers left
// unknown; inVersion keeping OpenAPI 3's kinds in Swagger; the Security
// Scheme not closed; the Swagger top's parameters left unknown;
// additionalOperations with no since; and swaggerKinds leaving each of
// servers, requestBody and callbacks unknown.
func TestTheTableRefusesARefWhereTheSpecAllowsNone(t *testing.T) {
	x := accepttest.File("x.yaml", "title: t\n")
	media := "paths:\n  /a:\n    post:\n      requestBody:\n        content:\n          multipart/form-data:\n"
	at := "paths['/a'].post.requestBody.content['multipart/form-data']."
	op := "paths:\n  /a:\n    get:\n"
	extra := "paths:\n  /a:\n    additionalOperations:\n      X:\n"
	for _, c := range []struct{ doc, path string }{
		{"openapi: 3.0.3\nsecurity:\n  - $ref: 'x.yaml'\n", "security[0].title"},
		{"openapi: 3.1.0\nsecurity:\n  - $ref: 'x.yaml'\n", "security[0].title"},
		{"openapi: 3.0.3\n" + media + "            encoding:\n              f:\n                $ref: 'x.yaml'\n", at + "encoding.f.title"},
		{"openapi: 3.1.0\n" + media + "            encoding:\n              f:\n                headers:\n                  $ref: 'x.yaml'\n", at + "encoding.f.headers.title"},
		{"openapi: 3.1.0\n" + media + "            encoding:\n              f:\n                contentType:\n                  $ref: 'x.yaml'\n", at + "encoding.f.contentType.title"},
		{"openapi: 3.2.0\n" + media + "            prefixEncoding:\n              - $ref: 'x.yaml'\n", at + "prefixEncoding[0].title"},
		{"openapi: 3.2.0\n" + media + "            itemEncoding:\n              $ref: 'x.yaml'\n", at + "itemEncoding.title"},
		{"openapi: 3.2.0\n" + media + "            itemEncoding:\n              style: form\n              encoding:\n                g:\n                  $ref: 'x.yaml'\n", at + "itemEncoding.encoding.g.title"},
		{"openapi: 3.1.0\ncomponents:\n  securitySchemes:\n    S:\n      type: oauth2\n      flows:\n        $ref: 'x.yaml'\n", "components.securitySchemes.S.flows.title"},
		{"openapi: 3.0.3\ncomponents:\n  securitySchemes:\n    S:\n      type: oauth2\n      flows:\n        implicit:\n          $ref: 'x.yaml'\n", "components.securitySchemes.S.flows.implicit.title"},
		{"openapi: 3.0.3\nwebhooks:\n  w:\n    $ref: 'x.yaml'\n", "webhooks.w.title"},
		{"openapi: 3.0.3\ncomponents:\n  pathItems:\n    P:\n      $ref: 'x.yaml'\n", "components.pathItems.P.title"},
		{"swagger: '2.0'\nsecurity:\n  - $ref: 'x.yaml'\n", "security[0].title"},
		{"swagger: '2.0'\n" + op + "      responses:\n        '200':\n          description: d\n          headers:\n            H:\n              $ref: 'x.yaml'\n", "paths['/a'].get.responses['200'].headers.H.title"},
		{"swagger: '2.0'\nresponses:\n  R:\n    description: d\n    headers:\n      H:\n        $ref: 'x.yaml'\n", "responses.R.headers.H.title"},
		{"swagger: '2.0'\nsecurityDefinitions:\n  S:\n    $ref: 'x.yaml'\n", "securityDefinitions.S.title"},
		{"swagger: '2.0'\n" + op + "      parameters:\n        - in: query\n          name: q\n          type: array\n          items:\n            $ref: 'x.yaml'\n", "paths['/a'].get.parameters[0].items.title"},
		{"swagger: '2.0'\nparameters:\n  P:\n    in: query\n    name: q\n    type: array\n    items:\n      $ref: 'x.yaml'\n", "parameters.P.items.title"},
		{"swagger: '2.0'\n" + op + "      servers:\n        - $ref: 'x.yaml'\n", "paths['/a'].get.servers[0].title"},
		{"swagger: '2.0'\n" + op + "      requestBody:\n        $ref: 'x.yaml'\n", "paths['/a'].get.requestBody.title"},
		{"swagger: '2.0'\n" + op + "      callbacks:\n        c:\n          $ref: 'x.yaml'\n", "paths['/a'].get.callbacks.c.title"},
		{"swagger: '2.0'\n" + extra + "          requestBody:\n            $ref: 'x.yaml'\n", "paths['/a'].additionalOperations.X.requestBody.title"},
		{"openapi: 3.1.0\n" + extra + "          requestBody:\n            $ref: 'x.yaml'\n", "paths['/a'].additionalOperations.X.requestBody.title"},
	} {
		t.Run(c.doc[:strings.IndexByte(c.doc, '\n')]+" "+c.path, func(t *testing.T) {
			failsWith(t, ext.Extract(t, `{"path": "`+c.path+`"}`, accepttest.File("o.yaml", c.doc), x), "stands where OpenAPI allows no $ref")
		})
	}
	for _, c := range []struct{ doc, path string }{
		{"openapi: 3.0.3\n" + media + "            encoding:\n              f:\n                headers:\n                  H:\n                    $ref: 'x.yaml'\n", at + "encoding.f.headers.H.title"},
		{"openapi: 3.1.0\ncomponents:\n  securitySchemes:\n    S:\n      $ref: 'x.yaml'\n", "components.securitySchemes.S.title"},
		{"openapi: 3.1.0\nwebhooks:\n  w:\n    $ref: 'x.yaml'\n", "webhooks.w.title"},
		{"openapi: 3.1.0\ncomponents:\n  pathItems:\n    P:\n      $ref: 'x.yaml'\n", "components.pathItems.P.title"},
		{"swagger: '2.0'\n" + op + "      responses:\n        '200':\n          $ref: 'x.yaml'\n", "paths['/a'].get.responses['200'].title"},
		{"swagger: '2.0'\n" + op + "      parameters:\n        - in: body\n          name: b\n          schema:\n            $ref: 'x.yaml'\n", "paths['/a'].get.parameters[0].schema.title"},
		{"openapi: 3.2.0\n" + extra + "          requestBody:\n            $ref: 'x.yaml'\n", "paths['/a'].additionalOperations.X.requestBody.title"},
	} {
		same(t, ext.Extract(t, `{"path": "`+c.path+`"}`, accepttest.File("o.yaml", c.doc), x), "x.yaml:1=t key title")
	}
}

// closedObject is an object of OpenAPI's types at one position, and the
// members below it where the versions allow a $ref and where they allow
// none, each written as the keys that reach it, such as examples.E.
type closedObject struct {
	versions []string // the versions the rows hold in
	doc, at  string   // the document up to the object's members, and the path to the object
	refused  []string // the members where a $ref is refused
	followed []string // the members where a $ref is followed
}

// refAt is the document c.doc with a $ref at the member m of its object,
// in the version v, and the path to the title the $ref names.
func (c closedObject) refAt(v, m string) (doc, path string) {
	ind := strings.Repeat(" ", len(c.doc)-len(strings.TrimRight(c.doc, " ")))
	doc = "openapi: " + v + "\n"
	if v == "2.0" {
		doc = "swagger: '2.0'\n"
	}
	doc += strings.TrimRight(c.doc, " ")
	path = c.at
	for i, k := range strings.Split(m, ".") {
		doc += ind + strings.Repeat("  ", i) + k + ":\n"
		if strings.Contains(k, "/") {
			path = strings.TrimSuffix(path, ".") + "['" + k + "']."
		} else {
			path += k + "."
		}
	}
	return doc + ind + strings.Repeat("  ", strings.Count(m, ".")+1) + "$ref: 'x.yaml'\n", path + "title"
}

// Each object the table knows is closed: a field it does not name for a
// $ref is plain, so a $ref in it is refused, whether the version defines
// the field as a string, a list or a map of no Reference Objects, or does
// not define it. That holds for the top of OpenAPI 3 and of Swagger,
// components, a Response, a Header, a Parameter, a Request Body, a Media
// Type, an Encoding, a Link and an Example in OpenAPI 3.0.4, 3.1 and 3.2,
// and Swagger 2.0's Parameter and Response. The fields only a later
// version defines (webhooks and components.pathItems from 3.1; $self,
// components.mediaTypes, a Media Type's itemSchema, prefixEncoding and
// itemEncoding and an Encoding's encoding and itemEncoding from 3.2) are
// plain before it. The fields that hold a Reference Object, a schema or a
// Path Item are still followed. Planted breaks: the top, components, the
// Swagger top, Response, Header, Link, Parameter, Request Body, Media
// Type, Example, Swagger Parameter and Swagger Response each not closed;
// defines passing every member in every version; childKind giving a
// member its kind before its version.
func TestEachObjectIsClosedToARef(t *testing.T) {
	v3, v30, v31, v32, sw := []string{"3.0.4", "3.1.1", "3.2.0"}, []string{"3.0.4"}, []string{"3.1.1"}, []string{"3.2.0"}, []string{"2.0"}
	before31, before32, from31 := []string{"3.0.4"}, []string{"3.0.4", "3.1.1"}, []string{"3.1.1", "3.2.0"}
	media := "components:\n  requestBodies:\n    B:\n      content:\n        text/plain:\n          "
	mediaAt := "components.requestBodies.B.content['text/plain']."
	content := "content.text/plain.schema"
	cases := []closedObject{
		{versions: v3, doc: "", refused: []string{"info", "security", "tags", "externalDocs", "x"}, followed: []string{"paths./a", "components.schemas.S"}},
		{versions: before31, doc: "", refused: []string{"jsonSchemaDialect", "webhooks.w"}},
		{versions: from31, doc: "", refused: []string{"jsonSchemaDialect"}, followed: []string{"webhooks.w"}},
		{versions: v3, doc: "components:\n  ", at: "components.", refused: []string{"schemas", "examples", "x"},
			followed: []string{"schemas.S", "responses.R", "parameters.P", "examples.E", "requestBodies.B", "headers.H", "securitySchemes.S", "links.L", "callbacks.C"}},
		{versions: v30, doc: "components:\n  ", at: "components.", refused: []string{"pathItems.P", "mediaTypes.M.schema"}},
		{versions: v31, doc: "components:\n  ", at: "components.", refused: []string{"mediaTypes.M.schema"}, followed: []string{"pathItems.P"}},
		{versions: v32, doc: "components:\n  ", at: "components.", followed: []string{"pathItems.P", "mediaTypes.M", "mediaTypes.M.schema"}},
		{versions: v3, doc: "components:\n  responses:\n    R:\n      ", at: "components.responses.R.",
			refused: []string{"description", "summary", "x"}, followed: []string{"headers.H", "links.L", content}},
		{versions: v3, doc: "components:\n  headers:\n    H:\n      ", at: "components.headers.H.",
			refused:  []string{"description", "required", "deprecated", "style", "explode", "examples", "x"},
			followed: []string{"schema", "examples.E", content}},
		{versions: v3, doc: "components:\n  parameters:\n    P:\n      ", at: "components.parameters.P.",
			refused:  []string{"name", "in", "description", "required", "deprecated", "allowEmptyValue", "style", "explode", "allowReserved", "x"},
			followed: []string{"schema", "examples.E", content}},
		{versions: v3, doc: "components:\n  requestBodies:\n    B:\n      ", at: "components.requestBodies.B.",
			refused: []string{"description", "required", "x"}, followed: []string{content}},
		{versions: v3, doc: media, at: mediaAt, refused: []string{"x"}, followed: []string{"schema", "examples.E", "encoding.f.headers.H"}},
		{versions: before32, doc: media, at: mediaAt, refused: []string{"itemSchema", "prefixEncoding", "itemEncoding.headers.H"}},
		{versions: v32, doc: media, at: mediaAt, followed: []string{"itemSchema", "itemEncoding.headers.H"}},
		{versions: v3, doc: media + "encoding:\n            f:\n              ", at: mediaAt + "encoding.f.",
			refused: []string{"contentType", "style", "explode", "allowReserved", "x"}, followed: []string{"headers.H"}},
		{versions: before32, doc: media + "encoding:\n            f:\n              ", at: mediaAt + "encoding.f.",
			refused: []string{"encoding.g.headers.H", "itemEncoding.headers.H"}},
		{versions: v32, doc: media + "encoding:\n            f:\n              ", at: mediaAt + "encoding.f.",
			followed: []string{"encoding.g.headers.H", "itemEncoding.headers.H"}},
		{versions: v3, doc: "components:\n  links:\n    L:\n      ", at: "components.links.L.",
			refused: []string{"operationRef", "operationId", "description", "server", "x"}},
		{versions: v3, doc: "components:\n  examples:\n    E:\n      ", at: "components.examples.E.",
			refused: []string{"summary", "description", "externalValue", "serializedValue", "x"}},
		{versions: sw, doc: "", refused: []string{"info", "host", "basePath", "schemes", "consumes", "produces", "securityDefinitions", "security", "tags", "externalDocs", "servers", "components", "definitions", "x"},
			followed: []string{"paths./a", "definitions.D", "parameters.P", "responses.R"}},
		{versions: sw, doc: "parameters:\n  P:\n    ", at: "parameters.P.",
			refused:  []string{"name", "in", "description", "required", "type", "format", "allowEmptyValue", "items", "collectionFormat", "maximum", "minLength", "pattern", "uniqueItems", "multipleOf", "x"},
			followed: []string{"schema"}},
		{versions: sw, doc: "responses:\n  R:\n    ", at: "responses.R.", refused: []string{"description", "headers", "x"}, followed: []string{"schema"}},
	}
	x := accepttest.File("x.yaml", "title: t\n")
	for _, c := range cases {
		for _, v := range c.versions {
			for _, m := range c.refused {
				doc, path := c.refAt(v, m)
				t.Run(v+" refuses "+path, func(t *testing.T) {
					failsWith(t, ext.Extract(t, `{"path": "`+path+`"}`, accepttest.File("o.yaml", doc), x), "stands where OpenAPI allows no $ref")
				})
			}
			for _, m := range c.followed {
				doc, path := c.refAt(v, m)
				t.Run(v+" follows "+path, func(t *testing.T) {
					same(t, ext.Extract(t, `{"path": "`+path+`"}`, accepttest.File("o.yaml", doc), x), "x.yaml:1=t key title")
				})
			}
		}
	}
}

// A Server Object's url that holds a {variable} is not literal wherever
// the Server Object stands, a Link's server as well as a list of servers;
// a url of another object is as the file writes it. Planted break: add
// marking only the url of an element of servers.
func TestAServerURLIsKnownByItsPosition(t *testing.T) {
	d := "openapi: 3.1.0\ncomponents:\n  links:\n    L:\n      server:\n        url: 'https://{env}.example'\n        variables: {env: {default: a}}\npaths:\n  /a:\n    get:\n      servers:\n        - url: 'https://{env}.example'\nexternalDocs:\n  url: 'https://{x}.example'\n"
	same(t, ext.Extract(t, `{"path": "components.links.L.server.url"}`, accepttest.File("o.yaml", d)), "o.yaml:6=https://{env}.example (not literal) key url")
	same(t, ext.Extract(t, `{"path": "paths['/a'].get.servers[0].url"}`, accepttest.File("o.yaml", d)), "o.yaml:12=https://{env}.example (not literal) key url")
	same(t, ext.Extract(t, `{"path": "externalDocs.url"}`, accepttest.File("o.yaml", d)), "o.yaml:14=https://{x}.example key url")
}

// In OpenAPI 3.0 a $id is a key like any, which 3.0's tools do not read,
// and in Swagger 2.0 a response's examples map media types to data. Planted
// break: arrive taking $id in every version.
func TestTheRulesOfARefFollowTheVersion(t *testing.T) {
	d := "openapi: 3.0.0\ninfo: {title: t, version: v}\ncomponents:\n  schemas:\n    I:\n      $id: x\n      properties:\n        p:\n          $ref: '#/components/schemas/T'\n    T:\n      type: string\n"
	same(t, ext.Extract(t, `{"path": "components.schemas.I.properties.p.type"}`, accepttest.File("o.yaml", d)), "o.yaml:11=string key type")
	sw := "swagger: '2.0'\ninfo: {title: t, version: v}\nresponses:\n  R:\n    description: r\n    examples:\n      application/json:\n        $ref: '#/x'\n"
	failsWith(t, ext.Extract(t, `{"path": "responses.R.examples['application/json'].a"}`, accepttest.File("s.yaml", sw)), "stands in data")
}

// A file is read as OpenAPI's loaders read it, and a file they read apart
// makes the rule unknown, naming the file and the line: one that does not
// parse, a repeated key, a merge key, a key YAML types as other than a
// string or a decimal integer, and a version the plugin does not read.
// A value under a tag other than !!str is not literal. Planted breaks:
// checkKey passing a repeated key; documentVersion passing a version
// written as a YAML number.
func TestAFileTheLoadersReadApartIsRefused(t *testing.T) {
	for data, want := range map[string]string{
		"openapi: 3.0.0\npaths: [":                     "o.yaml: ",
		"openapi: 3.0.0\na: 1\na: 2\n":                 `o.yaml:3: the key "a" is repeated in one mapping`,
		`{"openapi": "3.0.0", "a": 1, "a": 2}`:         `o.yaml:1: the key "a" is repeated in one object`,
		"openapi: 3.0.0\nb: &x {c: 1}\na:\n  <<: *x\n": "o.yaml:4: a merge key (<<)",
		"openapi: 3.0.0\nresponses:\n  0x10: x\n":      `o.yaml:3: the key "0x10" is a YAML int`,
		"openapi: 3.0.0\nresponses:\n  true: x\n":      `o.yaml:3: the key "true" is a YAML bool`,
		"openapi: 3.0.0\nresponses:\n  !x a: x\n":      `o.yaml:3: the key "a" carries the tag !x`,
		"openapi: 3.0\n":                               "o.yaml:1: openapi is not a string such as 3.1.0",
		"openapi: 3.3.0\n":                             "openapi is 3.3.0, a version after 3.2",
		"openapi: 4.0.0\n":                             "openapi is not a string such as 3.1.0",
		"swagger: 2.0\n":                               `o.yaml:1: swagger is not the string "2.0"`,
		"swagger: '2.0'\nopenapi: 3.0.0\n":             "declares both openapi and swagger",
		"openapi: 3.0.0\n---\nopenapi: 3.0.0\n":        "holds more than one YAML document",
		"":                                             "o.yaml: is empty",
		"openapi: 3.0.0\na: \"\u2028\"\n":              "holds \"\\u2028\", which YAML 1.1 reads as a line end",
		"openapi: 3.0.0\na: \xff\n":                    "o.yaml: is not UTF-8",
		"a: 1\n":                                       "none of the files is an OpenAPI or Swagger document",
	} {
		failsWith(t, ext.Extract(t, `{"path": "a"}`, accepttest.File("o.yaml", data)), want)
	}
	same(t, ext.Extract(t, `{"path": "a"}`, accepttest.File("o.yaml", "openapi: 3.0.0\na: !!int 017\n")), "o.yaml:2=017 (not literal) key a")
	same(t, ext.Extract(t, `{"path": "a"}`, accepttest.File("o.yaml", "openapi: 3.0.0\na: !!str 017\n")), "o.yaml:2=017 key a")
	same(t, ext.Extract(t, `{"path": "responses['200']"}`, accepttest.File("o.yaml", "openapi: 3.0.0\nresponses:\n  200: ok\n")), "o.yaml:3=ok key 200")
	same(t, ext.Extract(t, `{"path": "b.c"}`, accepttest.File("o.yaml", "openapi: 3.0.0\na: &x {c: 1}\nb: *x\n")), "o.yaml:2=1 key c")
}

// A selector reads each value as the specification types it, and refuses
// what its loaders read apart or what errata cannot see: a field that is
// no string, a server with a variable it does not define, a document
// with no servers, which OpenAPI serves at /, a variable whose default
// its enum does not hold, and a $ref where OpenAPI allows none. A default
// its enum holds gives the URL. Planted breaks: str passing a YAML
// number; serverURLs passing a document with no servers; inEnum passing
// a default the enum does not hold.
func TestASelectorRefusesWhatTheLoadersReadApart(t *testing.T) {
	for body, want := range map[string]string{
		"servers:\n  - url: http://{h}/\n":                                                 `o.yaml:4: the url names the variable "h", which the server's variables do not define`,
		"servers:\n  - url: http://{h}/\n    variables: {h: {enum: [a]}}\n":                `o.yaml:5: the variable "h" has no default`,
		"servers:\n  - url: http://{h/\n":                                                  "holds a { or a } that opens or closes no variable",
		"servers:\n  - url: http://{h}/\n    variables: {h: {default: a, enum: [b]}}\n":    `o.yaml:5: the default "a" of the variable "h" is not in its enum`,
		"servers:\n  - url: http://{h}/\n    variables: {h: {default: a, enum: []}}\n":     `o.yaml:5: the enum of the variable "h" is no list of strings`,
		"servers:\n  - url: http://{h}/\n    variables: {h: {default: a, enum: [a, 1]}}\n": `o.yaml:5: the enum of the variable "h" is no list of strings`,
		"servers:\n  - url: http://h}/\n":                                                  "holds a { or a } that opens or closes no variable",
		"servers:\n  - $ref: '#/x'\nx: {url: a}\n":                                         "stands where OpenAPI allows no $ref",
		"servers: []\n":                  "the document lists no servers, and OpenAPI then serves the API at /",
		"x: 1\n":                         "the document lists no servers",
		"servers:\n  - description: d\n": "o.yaml:4: a server has no url",
		"servers:\n  - url: 8080\n":      "o.yaml:4: a server's url is no string",
	} {
		failsWith(t, ext.Extract(t, `{"select": "server_urls"}`, accepttest.File("o.yaml", "openapi: 3.1.0\ninfo: {title: t, version: v}\n"+body)), want)
	}
	for body, want := range map[string]string{
		"paths:\n  pets: {}\n": `o.yaml:4: the path "pets" starts with no /`,
		"paths:\n  /a:\n    get:\n      $ref: '#/x'\nx: {operationId: a}\n": "stands where OpenAPI allows no $ref",
		"paths:\n  $ref: '#/x'\nx: {}\n":                                    "stands where OpenAPI allows no $ref",
		"paths: []\n":                                                       "o.yaml:3: paths is no mapping",
		"paths:\n  /a:\n    get:\n      operationId: 017\n":                 "o.yaml:6: operationId is no string; quote it",
	} {
		failsWith(t, ext.Extract(t, `{"select": "operation_ids"}`, accepttest.File("o.yaml", "openapi: 3.1.0\ninfo: {title: t, version: v}\n"+body)), want)
	}
	same(t, ext.Extract(t, `{"select": "server_urls"}`, accepttest.File("o.yaml", "openapi: 3.1.0\ninfo: {title: t, version: v}\nservers:\n  - url: http://{h}/\n    variables: {h: {default: a, enum: [b, a]}}\n")),
		"o.yaml:4=http://a/ key servers[0]")
	same(t, ext.Extract(t, `{"select": "operation_ids"}`, accepttest.File("o.yaml", "openapi: 3.1.0\ninfo: {title: t, version: v}\npaths:\n  /a:\n    get: {}\n")),
		"no value: no operation of the documents in o.yaml has an operationId")
	same(t, ext.Extract(t, `{"select": "paths"}`, accepttest.File("o.yaml", "openapi: 3.1.0\ninfo: {title: t, version: v}\n")),
		"no value: the documents in o.yaml name no path")
}

// operation_ids reads each version's methods, the operations of 3.2's
// additionalOperations, the callbacks of 3.x and the webhooks of 3.1 and
// later, in the order of the file; a callback that leads back to its own
// Path Item refuses. Planted breaks: methods leaving out trace;
// callbackIDs refusing a $ref'd callback.
func TestOperationIDsReadEveryOperation(t *testing.T) {
	v32 := `openapi: 3.2.0
info: {title: t, version: v}
paths:
  /a:
    trace: {operationId: tr}
    query: {operationId: q}
    additionalOperations:
      LINK: {operationId: link}
    post:
      operationId: p
      callbacks:
        onEvent:
          $ref: '#/components/callbacks/E'
webhooks:
  newPet:
    post: {operationId: hook}
components:
  callbacks:
    E:
      '{$request.body#/url}':
        post: {operationId: cb}
      x-note: {post: {operationId: no}}
`
	same(t, ext.Extract(t, `{"select": "operation_ids"}`, accepttest.File("o.yaml", v32)),
		`o.yaml:5=tr key paths["/a"].trace`,
		`o.yaml:6=q key paths["/a"].query`,
		`o.yaml:8=link key paths["/a"].additionalOperations.LINK`,
		`o.yaml:10=p key paths["/a"].post`,
		`o.yaml:21=cb key paths["/a"].post.callbacks.onEvent["{$request.body#/url}"].post`,
		`o.yaml:16=hook key webhooks.newPet.post`)
	v30 := strings.Replace(strings.Replace(v32, "3.2.0", "3.0.3", 1), "webhooks:", "x-webhooks:", 1)
	same(t, ext.Extract(t, `{"select": "operation_ids"}`, accepttest.File("o.yaml", v30)),
		`o.yaml:5=tr key paths["/a"].trace`,
		`o.yaml:10=p key paths["/a"].post`,
		`o.yaml:21=cb key paths["/a"].post.callbacks.onEvent["{$request.body#/url}"].post`)
	sw := "swagger: '2.0'\ninfo: {title: t, version: v}\npaths:\n  /a:\n    trace: {operationId: tr}\n    get: {operationId: g}\n"
	same(t, ext.Extract(t, `{"select": "operation_ids"}`, accepttest.File("o.yaml", sw)), `o.yaml:6=g key paths["/a"].get`)
	loop := "openapi: 3.1.0\ninfo: {title: t, version: v}\npaths:\n  /a:\n    $ref: '#/components/pathItems/A'\ncomponents:\n  pathItems:\n    A:\n      post:\n        callbacks:\n          c:\n            '{$url}':\n              $ref: '#/components/pathItems/A'\n"
	failsWith(t, ext.Extract(t, `{"select": "operation_ids"}`, accepttest.File("o.yaml", loop)), "o.yaml:9: a callback leads back to the Path Item it stands in")
}

// In Swagger 2.0 a server's URL is each scheme with the host and the
// basePath, at the host's line, and an operation's own schemes give URLs
// of their own; with no host or no schemes the URL is the one the
// document is fetched from, which errata cannot see. Planted breaks:
// swaggerURLs leaving out the basePath; swaggerURLs passing a document
// with no schemes.
func TestSwaggerServerURLsAreSchemeHostAndBasePath(t *testing.T) {
	sw := "swagger: '2.0'\ninfo: {title: t, version: v}\nhost: api.example.com:8443\nbasePath: /v1\nschemes: [https, http]\npaths:\n  /a:\n    get:\n      schemes: [wss]\n"
	same(t, ext.Extract(t, `{"select": "server_urls"}`, accepttest.File("s.yaml", sw)),
		"s.yaml:3=https://api.example.com:8443/v1 key schemes[0]",
		"s.yaml:3=http://api.example.com:8443/v1 key schemes[1]",
		`s.yaml:3=wss://api.example.com:8443/v1 key paths["/a"].get.schemes[0]`)
	failsWith(t, ext.Extract(t, `{"select": "server_urls"}`, accepttest.File("s.yaml", strings.Replace(sw, "host: api.example.com:8443\n", "", 1))), "s.yaml:1: the document names no host")
	failsWith(t, ext.Extract(t, `{"select": "server_urls"}`, accepttest.File("s.yaml", strings.Replace(sw, "schemes: [https, http]\n", "", 1))), "s.yaml:1: the document names no schemes")
	failsWith(t, ext.Extract(t, `{"select": "server_urls"}`, accepttest.File("s.yaml", strings.Replace(sw, "basePath: /v1", "basePath: v1", 1))), `s.yaml:4: the basePath "v1" starts with no /`)
	failsWith(t, ext.Extract(t, `{"select": "server_urls"}`, accepttest.File("s.yaml", strings.Replace(sw, "[https, http]", "[https, ftp]", 1))), `the scheme "ftp" is none of http, https, ws and wss`)
	failsWith(t, ext.Extract(t, `{"select": "server_urls"}`, accepttest.File("s.yaml", strings.Replace(sw, "api.example.com:8443", "https://api.example.com", 1))), "is no host and port")
	same(t, ext.Extract(t, `{"select": "server_urls"}`, accepttest.File("s.yaml", strings.Replace(sw, "basePath: /v1\n", "", 1))),
		"s.yaml:3=https://api.example.com:8443 key schemes[0]",
		"s.yaml:3=http://api.example.com:8443 key schemes[1]",
		`s.yaml:3=wss://api.example.com:8443 key paths["/a"].get.schemes[0]`)
}

// Every file of the request is parsed, so one that does not parse makes
// the rule unknown though no $ref names it; and each file that is a
// document gives its values, in the request's order. Planted break: read
// parsing only the files a $ref names.
func TestEveryFileIsParsedAndEveryDocumentRead(t *testing.T) {
	a := accepttest.File("a.yaml", "openapi: 3.1.0\npaths:\n  /a: {}\n")
	b := accepttest.File("b.json", `{"swagger": "2.0", "paths": {"/b": {}}}`)
	same(t, ext.Extract(t, `{"select": "paths"}`, a, accepttest.File("frag.yaml", "x: 1\n"), b),
		`a.yaml:3=/a key paths["/a"]`, `b.json:1=/b key paths["/b"]`)
	failsWith(t, ext.Extract(t, `{"select": "paths"}`, a, accepttest.File("frag.yaml", "x: [\n")), "frag.yaml: ")
}
