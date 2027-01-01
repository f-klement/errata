# A render marks the paths a varying source writes

The Kubernetes plugin marks every object of a template that can reach a value errata cannot vouch
for, such as a random function or the clock, with `errata/not-literal`
([ADR 0036](0036-a-plugin-reads-a-providers-render-as-files-under-the-paths-the-objects-came-from.md),
#367). A Deployment template that writes `rollme: {{ randAlphaNum 5 }}` beside its container's
`securityContext` has the whole Deployment marked, so a rule over the `securityContext` is unknown,
and under `skip_not_literal` it reads nothing of that Deployment. #370 asks for the mark at the
grain of the paths the varying source writes. This record is that design.

## A mark at the document's grain is not enough

A mark for each YAML document would cost no new protocol member, but the ticket's own case is one
document: the annotation and the `securityContext` are in one Deployment. In the chart #367
measured, #367 already took the count of marked templates to 0. A mark at the document's
grain would gain nothing in either. Not chosen.

## The plugin shows which paths vary by a second render

Comparing renders can show that a value varies, never that it does not, so the parse tree still
decides what may vary (reach.go). The plugin narrows a template's mark only where the tree shows
that the varying source is a cut: one action whose output cannot change the YAML around it.

- Its last function, before any `quote` or `squote`, is confined: its output, whatever its input,
  is only characters of `[A-Za-z0-9+/=-]`, which hold no YAML syntax. A function whose output may
  be empty, such as `b64enc` or `randAlphaNum` with a count that is not written out, needs a
  `quote`, since `key: [{{ x }}]` is a list of one or of none.
- It declares no variable and calls no mutator and no `tpl`, so leaving it out changes nothing
  else; an include it makes has the root for its data.
- Nothing else in the template, or in a template it includes, reaches a value errata cannot vouch
  for, and no template of the render that does may change the values.

The plugin then renders the chart a second time, the sentinel render, with each varying cut's
pipeline replaced by a marker string, and compares each document of the template with its first
render. They must be equal but at scalars that hold a marker, and each marker must land in one;
those scalars are the marked paths. A marker in a key, in `apiVersion`, `kind`, `metadata.name`
or `metadata.namespace`, in no value at all, a difference anywhere else, a sentinel render that
fails or grows past `max_bytes`, and a template whose text holds the marker's prefix already leave
the object marked whole. The sentinel text is the template's parse tree written out, so the
comparison is also the check that it writes out as Helm reads it. A branch on a varying value is
an `if`, `with` or `range`, never an action, so it is no cut and the object stays whole.

## Protocol 6 carries the paths

A render reply of protocol 6 may mark an object with `errata/not-literal-paths`, a JSON array of
RFC 6901 pointers into the object as the reply writes it once errata's annotations are removed.
`errata/not-literal: "true"` still marks the whole object. By the rule of
[ADR 0030](0030-a-plugin-names-the-files-its-tool-searches-and-errata-sends-them.md#a-new-version-3)
a member given a new meaning is a new version: an errata of protocol 5 would read the annotation
as one of the object's own, and every value of a varying object as literal.

- errata-ext-kubernetes speaks 2, 4 and 6. It writes paths only to a request of protocol 6, and to
  2 or 4 it marks such an object whole, so neither an older errata nor an older plugin loses the
  mark.
- errata refuses the annotation in a reply below 6, a value that is no JSON array of strings, and
  a pointer that is not RFC 6901 or names no node of the object, so the rule is unknown and never
  read as literal. A pointer that is the whole object or ends at a key named `apiVersion`, `kind`,
  `name` or `namespace` marks the object whole, since a selector may read the value there.

The annotation rides with its object, so a reply needs no index of files and documents.

## What a marked path means to a reader

The `rendered` kind reads the objects twice, the second time with each marked node replaced by a
text of its own, and a value that holds that text holds a marked path: the reader decides what a
value covers, a scalar or a node handed over whole with its keys, and errata needs no second
reading of paths. `skip_not_literal` then leaves out only the values at marked paths. A filter in
the entry's path, `fields` or `object_fields` selects by a value, which a marked path may change,
and a second read that selects other values shows the same; either reads every value of an object
with marks as not literal.

A read that selects nothing has no value to mark. Before #416 the `rendered` kind returned it as an
empty list, so with `allow_empty` a negated `exists`, an `all` or a `size() == 0` passed on a filter
beside a marked value, where the value the source writes could have been selected. A read that
selects no value of an object whose source varies is therefore unknown, naming the plugin, where its
path may reach a value the source writes: the object is marked whole, or the path, read from the
object or from the container, port, mount or volume the entry names, does not leave every marked
pointer at some step (a filter never does). An object marked whole is matched by the selector's kind
alone: the mark may hold its apiVersion, name or namespace, as a chart's Capabilities choose an
apiVersion, so a selector by any of them may select it in another render. Kind stays literal for
this match, though a marker there also marks the object whole: a template whose kind varies is rare,
and reading it as varying would make every empty read of a chart with any whole mark unknown. A path
apart from every mark, such as a field the object does not write, still reads empty, and so does any
read of an object that does not vary. The live kind holds a reply's marked files to the same rule
([ADR 0043](0043-a-live-read-marks-the-values-it-could-not-read-for-sure.md)).

The `applied` kind and a plugin's entry that names a render keep the object's grain: a predict may
move or default what a path names, and a plugin's value names a line, not a path. An applied entry
lost a rendered object's mark altogether before this change, since the predict returns objects
with no annotation; errata now carries the mark from each rendered object to the object the predict
returns for it.

A read of no value from such an object is unknown wherever the entry selects it, whatever path it
reads (#462): the entry reads the object at its grain, and the running system may write what the
path names on account of a varying value elsewhere in the object, as a webhook injects a sidecar
on an annotation. The cost is that an empty applied read of an object with any mark, such as a
chart's `rollme` annotation, is unknown. The selector matches the object by kind alone only where
its apiVersion, name or namespace may vary: the rendered object or the predicted one is marked
whole, which the plugin does where a marker lands in one of them, or the predicted object matches
no rendered one in a file with a mark. An object whose render marks only paths keeps its identity,
so a read of another object of its kind beside it stays empty.

## Considered options

- **A member of the render reply beside `files`.** It would need an index of each file and
  document, which the annotation has by riding with its object. Not chosen.
- **A mark at the document's grain.** It fails the ticket's own case, above. Not chosen.
- **Comparing two real renders.** Two renders can show only that a value varies. Not chosen.
- **Every confined function without a quote.** An empty output changes the structure. Not chosen.

## Consequences

errata speaks protocols 1 to 6; dropping one is a breaking change. A chart with a cut costs one
more render in the plugin. A value a varying source writes outside a cut, such as a `now | date`
annotation, still marks its whole object.
