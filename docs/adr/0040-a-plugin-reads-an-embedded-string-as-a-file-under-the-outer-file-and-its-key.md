# A plugin reads an embedded string as a file under the outer file and its key

An `embedded` step parses a string as `yaml`, `json` or `toml`
([ADR 0007](0007-embedded-reads-a-document-a-string-holds.md)). Some charts carry a config in a
format only a plugin reads: OpenBao's and Vault's Helm charts take the server's HCL config as a
string value (`server.standalone.config`, `server.ha.config`, `server.ha.raft.config`), and a rule
that the storage backend is set read that HCL with a regex. The `hcl` plugin reads HCL files, but
a step could not hand it a string. The owner decided the two open points of #364 on 2026-12-13;
this record is that design.

## The step names the plugin's kind as its format

A step may name the kind of a plugin the lock pins: `{format: hcl, path: storage.pebbledb.path}`.
Every key of the step but `format` is the plugin's, and config decodes them as an entry of the
plugin's kind, with the same checks of case, of YAML 1.1 strings and of required fields, and sends
it in the plugin's build request with the plugin's other entries. The step takes none of errata's
keys of an entry (`file`, `files`, `max_bytes`, `render`): the strings are its files, and the outer
entry's `max_bytes` bounds them.

A format that is not `yaml`, `json` or `toml` and names no plugin the lock pins does not load,
and the message names the command that installs it. A pinned plugin errata cannot run, one not
installed or one that provides no extract, loads, and its rule is unknown, as for an entry of the
plugin's kind.

## The strings reach the plugin as the files of one extract request

errata sends every string the step before selects as one file of the ordinary extract request,
whose `files` member already carries a set of files. There is no new message or member, so the
protocol does not change, and a plugin reads a string with the same reading code, refusals and
bounds as a file. It is the mechanism of a render
([ADR 0036](0036-a-plugin-reads-a-providers-render-as-files-under-the-paths-the-objects-came-from.md)):
errata sends the plugin files it made, and places the values itself.

A plugin that reads one file (`where: file`) is refused, since a step sends every string it
selects. So are a plugin whose entry searches the repository, since a step sends no repository,
and one whose entry reads other extractors' values, since a step has none to send. No string
starts no plugin, so `allow_empty` decides.

## The synthetic path names the outer file and the key

A string has no path of its own, so errata makes one: the outer file's path, cleaned, then each
key on the way to the string as a path segment, an item of a sequence as `[n]`. Through a step
before it, the keys in the outer string come first. `server.standalone.config` of
`charts/openbao.values.yaml` reaches the plugin as `charts/openbao.values.yaml/server/standalone/config`.

- **A message names the string.** A plugin's error names its file, and the path tells the reader
  which string of which file failed. errata also wraps the error with the outer file and the
  chain of paths.
- **The key's last name is the file name.** A plugin that chooses by extension or base name, as
  `cfn` reads `path.Ext`, sees a ConfigMap's `data['config.hcl']` as `config.hcl`.
- **A key a path cannot hold is escaped** as a URL escapes it: `/`, `\`, `%` and `#`, a control
  character, a direction control, a line or paragraph separator and a byte that is not UTF-8 are
  written `%XX`. The empty key is `''`, and `.` and `..` are `%2E` and `%2E%2E`, so no segment
  splits, steps up or acts on a terminal that prints the path. The root, which has no key, is `$`.
- **Every path is unique.** The same key in two documents of one file takes `#2`, `#3` and so on
  after it. A string selected twice, as through a YAML alias, is sent once, and its values come
  back for each selection.
- **A path is short.** A key past 256 bytes keeps at most its last 256 bytes after a segment
  `...`, since errata bounds a reply by the longest path of its request for each value. The cut
  keeps whole segments; only a last segment longer than 256 bytes keeps its end alone, cut at a
  character. So the cut makes no empty segment, `.` or `..` either.

## Every value is at the string's line

A value the plugin returns, and each node of its data, is placed at the outer file and the line
where its string starts, the line every message about the string names. For a quoted or folded
string that is also where ADR 0007 puts the values of a `yaml`, `json` or `toml` step. A literal
block scalar (`|`) keeps its lines, and a built in step reports each value at its own line there;
a plugin's step does not. The plugin counts lines in the string's text, after YAML removed the
indent, a value of line 0 holds for the whole string, and one rule for every string keeps the
place a reader looks for the same whatever the string's style.

## What is literal

A value the plugin marks not literal stays so. A string the file only computes, such as one under
a tag errata does not know, makes every value the plugin reads in it not literal, as it makes a
built in step's values (`MarkComputed`). A plugin that finds no value in such a string, or says
`no_value` of it, makes the rule unknown: the plugin read what the file wrote, so that the string
holds nothing is not the file's, as a built in step refuses a path that selects nothing in a node
the file only computes. The entry is described as one whose values may be not
literal, with the plugin's label after the kind's (`yaml, then hcl`) and the plugin's shape.

## A plugin's format only in the last step

A plugin returns values, not a string a step after it could read, so a step of a plugin's format
must be the last of the chain. One in a step before the last is refused at load with a message
that says so, whether or not the plugin is pinned. `as` does not apply to the plugin's values,
whose shape the plugin's description gives, and is refused beside such a step.

## Bounds and failures

The strings count against the outer entry's `max_bytes` with every document a built in step parsed
out of a string, and past it the rule is unknown before the plugin starts. The request's
`max_bytes` is the outer entry's. The plugin runs under the read's context and the extract's 30 s
bound. A plugin that fails, replies with an error, or returns a value that errata refuses makes
the rule unknown; a `no_value` reply is no value, which `allow_empty` decides, unless a string
sent is one the file only computes (What is literal).

## Considered options

- **A new member of the extract request**, such as `strings` beside `files`. Every plugin would
  need a second reader, and #345's render would use another mechanism. Not chosen.
- **A synthetic path by index**, such as `values.yaml/0`. A message would name a string nobody can
  find, and a plugin that chooses by extension would see none. Not chosen.
- **The path the rule wrote**, such as `values.yaml/server.standalone.config`. A `[*]` selects many
  strings under one text, and the key's last name would end in `']` for a quoted key. Not chosen.
- **A plugin's reply feeding another step**, such as HCL that holds a JSON string. A plugin's
  value is text after the plugin read it, at a line of the string; a further step would place it
  nowhere errata can map. Not chosen.

## Consequences

A rule can read a config in any format a plugin reads, in a string of a YAML, JSON or TOML file.
An entry whose last step is a plugin's costs one extract request for each outer file it reads. A
value read by a plugin in a block scalar is reported at the scalar's first line, not its own.
