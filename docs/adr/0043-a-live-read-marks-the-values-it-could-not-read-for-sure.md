# A live read marks the values it could not read for sure

errata-ext-baremetal writes some documents with a field it cannot read: `stat` on a host whose
`stat` takes no `-c` reads no mode and no owner, and `fail2ban: {jail}` cannot split journal
matches such as Debian 13's default `_SYSTEMD_UNIT=ssh.service + _COMM=sshd`. Until now the plugin
left such a field out and named it under `unknown`. A field left out reads as empty, and a rule
whose `allow_empty` lists its extractor and asks an every-term or negated question over it (`all`,
`!exists`, `!(x in m)`, `size() == 0`) comes out true though the value is unknown. Verify pass 2 of
#373 showed it with `!matches.exists(m, m.contains('_COMM=sshd'))` on Debian's sshd jail. #376 asks
for the mark [ADR 0041](0041-a-render-marks-the-paths-a-varying-source-writes.md) gave a render's
objects, for a live read's files. This record is that design.

## Protocol 7 carries the marks beside the files

A read reply of protocol 7 that holds files may hold `not_literal`: for a file of one JSON
document, RFC 6901 pointers into it, each naming a value the plugin wrote without reading it for
sure. The plugin writes such a field all the same, from what it has, so a rule over it finds a
value and errata can mark it: stat's unread fields empty, the journal matches as `status` wrote
them, one term of one group. It still names them under `unknown`.

A render's mark is an annotation in the object's metadata, since every rendered object has one. A
read's file is any document the plugin writes, so the mark is a member of the reply, beside
`reconcilers`, which also names a file of the reply. A pointer into a file that is not one JSON
document names nothing, so errata refuses one there. By the rule of
[ADR 0030](0030-a-plugin-names-the-files-its-tool-searches-and-errata-sends-them.md#a-new-version-3)
a new member is a new version.

- errata-ext-baremetal speaks 4 and 7. It writes the fields and the marks only to a request of
  protocol 7, and to 4 it leaves the fields out as before, so an older errata reads what it read.
- errata refuses `not_literal` in a reply below 7, in a reply to a read of objects (the kubernetes
  form, whose objects carry `errata/not-literal-paths`), beside no files, naming a file the reply
  does not hold or one an earlier entry names, with no path, or with a pointer that is not RFC 6901
  or names no node of the file, or a member whose key its object holds twice: the rule is unknown,
  never read as literal.

## What a marked path means to a reader

errata reads the file with the entry's reader, then a second time with each marked node written,
in the file's bytes, as a sentinel string, the rest byte for byte as it was. A value whose text,
or a key or a scalar of whose data, holds the sentinel holds a marked path, as for the `rendered`
kind. A marked value's message names the plugin as the cause.

The second read finds only the values that hold a marked node. A path that goes below the node,
such as `filter.journal_matches[*][1]` under `/filter/journal_matches`, selects what an unread value
decides: one more term would add a value, and a list errata reads whole may hold none. So errata
compares the reader's path with each pointer, step by step, before the second read. A step that
names another key or index than the pointer's token leaves the mark (apart). A path that ends at
the pointer or above it reaches the mark (over). A path that goes on past the pointer's last token
is under it, and so is a reader errata cannot place: one with a filter, a key other than `path`
and `as`, or a step pathstep does not read, such as a negative index.

- A read under a mark makes every value of the file not literal. So do a file that holds the
  sentinel already and a second read that selects other values or lines.
- A read of no value is unknown, naming the plugin, unless the path is apart from every mark. A
  path that reaches or goes below a mark may find nothing because of a value the plugin could not
  read; a path apart from every mark, such as `filter.file_list`, reads empty as before, so
  `allow_empty` still passes a rule over a field the plugin did not write and did not mark.

`errata plugin record` refuses a reply with marks: a fixture records files alone, so its witness
would read the marked values as literal.

## Considered options

- **A field in each file (`wire.File`).** It would change the request's files too, and every op's
  bounds, for a mark only a read gives. Not chosen.
- **A placeholder errata knows, with no mark.** errata cannot tell a placeholder from a value the
  tool wrote. Not chosen.
- **Keep the field out and teach the rule.** A missing field is no value at all, so nothing marks
  it; `allow_empty` would need to know which extractors the plugin could not read. Not chosen.
- **Mark each scalar below a node rather than the node.** A placeholder list of none has no scalar
  to mark. The node mark has the same gap on its own: a path below it reads nothing in both reads,
  and only the step-by-step comparison of path and pointer above tells that read from an absent
  field. With that comparison either form works; the node is chosen because a plugin can name it
  without knowing what it failed to read. Not chosen.
- **Every empty read of a marked file unknown.** It closes the gap without comparing paths, but a
  rule over a field absent for another reason, such as `filter.file_list` on a jail on the journal
  whose matches are unsure, becomes unknown too. Not chosen.

## Consequences

errata speaks protocols 1 to 7. A marked file costs one more read of it by the entry's reader. A
rule over a field the plugin could not read is unknown under every form, `allow_empty` or not, and
under `skip_not_literal` it reads nothing there, but for a read that selects no value of the file,
which is unknown under `skip_not_literal` too. A read whose path is apart from every mark is as it
was without marks. The rendered kind's marks (ADR 0041) still let a read of no value pass under
`allow_empty`; that gap is tracked apart. A live rule whose reply holds marks has no
recorded witness.
