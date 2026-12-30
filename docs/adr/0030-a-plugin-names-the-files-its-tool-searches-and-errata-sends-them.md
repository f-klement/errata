# A plugin names the files its tool searches, and errata sends them

Protocol 1 sends a plugin the files its entry lists and nothing else
([ADR 0020](0020-a-plugin-is-an-executable-errata-speaks-to-over-stdin-and-stdout.md)). That is
enough for a plugin that reads a file, such as `csv`. It is not enough for one that stands for a
tool that searches for its configuration. ruff reads the first of `.ruff.toml`, `ruff.toml` and
`pyproject.toml` that exists, in the directory of the files it checks and then in each directory
above it; mypy, pytest, flake8, isort, pyright, black and pylint search in a like way, each with
its own names, and some end their walk at a repository's top.
An entry `python-tool: {file: pyproject.toml, tool: ruff, key: line-length}` in a repository that
also holds `ruff.toml` hands the plugin `pyproject.toml` alone. The plugin cannot tell a file the
entry left out from a file that is not there, so it answers from `[tool.ruff]`, which ruff
ignores. That is a wrong value, and errata's rule is that a wrong value is never acceptable,
while a refusal always is. The review of the python-tool plugin found this (finding 4), and the
owner decided on 2026-11-29 that a kind's build description declares the paths its tool searches,
and errata checks them. This record is that design.

## The description names the searches

The build reply's description of an entry gains `searches`: a list of places, each a start
directory `dir` relative to the root (or, left out, the directory of the entry's `file`), the
`names` the tool tries there in its order, `up`, which searches each directory above the start
too, nearest first, and `stop`, names whose presence in a directory ends that walk after it. The [plugin protocol](../plugin-protocol.md#protocol-3) is the specification.

The searches belong to the build reply, not to describe, because they depend on the spec: mypy's
names are not ruff's, and the python-tool plugin's `dir` field is where its tools start. `names`
are plain paths, never globs, so errata knows every path at load and bounds them there: 1024 paths
an entry at most, each one a path an entry's `file` could be. `patterns`, below, are the one place
a search matches what a directory holds.

A walk upward stops at the root and never passes it. mypy, isort, black and pylint stop sooner, at
the first directory above the start that holds a `.git` or a `.hg`. Without `stop` an entry whose
`dir` is inside a submodule or a nested repository would get the files above that boundary, and
the plugin would answer from one of them while the tool reads its user configuration or its
defaults: a wrong value. A plugin could not declare `.git` as a name to look for, since the root's
`.git` is a directory and a searched directory makes the rule unknown. So `stop` belongs to the
search. errata looks at a stop name as a read looks at a file, following links, and never reads
it, so the `.git` file of a submodule counts as the directory does, and a link that leads nowhere is
not there, as it is to the tools. Stopping short of the tool is safe, as the plugin then finds nothing
and says so; only walking past the tool's stop gives a wrong value, which is why a stop name errata
cannot look at refuses the entry. black ends its walk at a `pyproject.toml` that holds
`[tool.black]` too, which no name can test. Its plugin declares `pyproject.toml` with the stop
names `.git` and `.hg`, takes the nearest file sent that holds `[tool.black]`, and when none does,
says it found nothing, never that black uses its defaults, since the request cannot show whether
the walk ended at a stop or at errata's root. The repository is what errata reads; a tool's
file above the root, such as a user's own configuration, is not in a clone, and ADR 0020 keeps a
plugin inside the repository by handing it no other file. The plugin says, when the walk finds
nothing, where the tool would look next, as the python-tool plugin already does.

## errata sends every searched file that exists

Two designs keep the plugin from answering from the wrong file. errata could refuse an entry
whose `files` do not cover a searched path that exists, naming the file; or errata could read each
searched path that exists and send it beside the entry's own files. errata sends them.

- **The plugin sees what the tool sees.** With every file the tool would try in the request, the
  plugin finds the first its tool takes, as the tool does. A searched path that is not there is
  passed over, as the tool passes over it. Whether a file exists is errata's to say, from the
  same tree, the same checks and, on a witness, the same index as every other read. A tool that
  fails on a path through a file, as jsonnet does, learns of it from `not_dirs`
  (docs/plugin-protocol.md, Protocol 7).
- **The author writes nothing more.** Under refusal the author would list every file the tool
  might read in every directory up to the root, `files: ["services/api/ruff.toml",
  "services/api/.ruff.toml", "services/ruff.toml", ...]`, and add each one a refusal names, the
  first time a new file appears in the tree. Sending needs no list: an entry that declares
  searches may leave out `file` and `files`, so `{tool: ruff, key: line-length, dir: services/api}`
  is the whole entry.
- **The guard is the same either way.** Both designs rest on the plugin naming its tool's names
  correctly, which its tests hold against the tool's source. Neither lets an author's list be
  wrong, and sending leaves no list to be wrong.

A searched file gets every check an entry's file gets: inside the repository, no link out, not a
directory, a device or a FIFO, and the entry's files and the searched ones together at most
`max_bytes`. One that fails makes the rule unknown before the plugin starts. A path the entry and a
search both name is sent once. A file two different paths lead to is sent under each, since the
tool takes it by one of them: an entry that lists the root's `ruff.toml` must not hide the
`services/api/ruff.toml` that links to it. A search whose start directory is not there is refused,
as a `file:` that is not there is. An entry that declares a search runs the plugin even when
nothing is found, so the plugin's `no_value` can say where the tool looks next.

## Names made from the entry's file

The MSBuild plugin's review found a tool whose files no list of names can give. MSBuild imports
`<project>.user` beside the project, and each `<project>.*.props` and `<project>.*.targets` directly
in the project's `obj` directory, matching the wildcard in any case and, on a file system that
ignores case, taking any case of `obj` and of `.user` too. The names hold the project's own name,
which the build reply cannot write since a spec does not carry the entry's `file`, and a run of
bytes no list can enumerate. Without them the plugin cannot tell a `.user` file the entry left out
from one that is not there, so it can give no project of an SDK a literal value.

A search may hold `patterns` beside `names`, and `fold`. In a pattern `{file}` stands for the last
name of the entry's `file`, and `*` in the last name matches any run of bytes; with `fold`, each
name of a pattern matches in any case. errata lists each directory a pattern needs and sends each
file it matches, as it sends a searched path. The MSBuild search is
`{"names": [], "patterns": ["{file}.user", "obj/{file}.*.props", "obj/{file}.*.targets"], "fold": true}`.

- **Smallest step that says it.** One token and one wildcard cover a name made from the file and
  a run of bytes no one can list. A `*` before the last name, `**`, `?` and classes are left out:
  no tool this was designed for needs them, and each would make a pattern list more directories.
  Protocol 8 adds `**`, for Helm's `templates` and Ansible's `group_vars` ([ADR
  0045](0045-a-search-walks-below-a-directory-and-reports-the-directories-it-names.md)).
- **Over, not under.** `fold` matches a name two ways, and either is a match. The first folds
  each rune as Go's `strings.EqualFold` does, which takes more names as equal than NTFS or .NET's
  ordinal compare does. The second keys both sides as APFS does: Unicode's NFD, then full case
  folding (Apple's APFS reference, "Filesystem Objects", with the fold as the linux-apfs-rw
  driver's table spells it out). It drops the 16 code points HFS+ ignores before NFD, and after
  it folds Georgian Asomtavruli and Nuskhuri to Mkhedruli and eight Cyrillic letters to the Latin
  ones HFS+ decomposes them to, as HFS+'s tables do (TN1150) and Unicode's do not. Last it folds
  each rune as the first way does, since x/text's full fold leaves the two Cherokee cases apart. So
  MSBuild on macOS opening an NFD `Äpp.csproj.user` for the NFC `Äpp.csproj` of the config, or
  `STRASSE.csproj.user` for `Straße.csproj`, finds errata sending that file. The first way keeps
  `fold` from ever taking less than no `fold`: an `a` and a combining ring that a `*` splits are
  one character to the APFS key. A plugin whose tool runs on a file system that ignores case or
  normalisation sets `fold`. A file errata sends and the tool would not take is one the plugin
  passes over; a file the tool takes and errata does not send is a wrong value. The key needs
  `golang.org/x/text`'s `unicode/norm` and `cases`, a module errata already held for another
  dependency and now requires directly; the standard library has neither.
- **Whole or refused.** A listing is refused rather than cut short wherever errata cannot say it
  holds what a clone holds: a directory through a link out of the repository, a name a sparse
  checkout leaves out that the pattern matches, an index that cannot be read. On a witness the
  listing is the index's. So the request holds every file the search finds, and a plugin may read
  a name the request lacks as a file the repository lacks.
- **Bounded at load and at read.** A pattern counts as one path in each directory toward the 1024
  of an entry, checked at load. What it matches depends on the tree, so the listings of one entry
  read at most a walk's 1000000 entries and its patterns match at most the 10000 files of a
  `files:` key, and the entry is refused past either.

The member belongs to protocol 3, which no release has spoken yet, so it changes no version a
plugin may already choose.

## A new version, 3

ADR 0020 and the specification's Versions section say every change to a request or a reply is a
new version, so that within one version neither side meets a member it does not know. An optional
member in protocol 1 would break that: an errata of today decodes a build reply strictly and would
refuse a description that held `searches`, and a plugin could not tell from the version it chose
whether errata would send it the searched files. So `searches` is protocol 3, which is protocol 2
with that member. errata offers `[1, 2, 3]`. A plugin that chooses 1 or 2 declares no search and is
sent its entry's files alone, as before; a description of protocol 1 or 2 that holds `searches` is
refused. Protocol 3 keeps protocol 2's describe, so an extractor plugin that chooses it writes
`"operations": ["extract"]`, and the line between versions stays one integer.

## Considered options

- **The extract request carries the entry's globs, and the plugin refuses when a candidate path
  matches none.** The plugin still could not tell whether a candidate exists, since it reads no
  file, and it would need a second copy of errata's glob matcher. Not chosen.
- **errata refuses an entry whose files miss a searched path that exists**, naming the file. It
  keeps the wrong value out, as sending does, and costs the author a list of the tool's files and
  a new refusal each time the tree gains one. Not chosen.
- **An optional member of protocol 1.** It breaks the version rule above. Not chosen.
- **Globs in `names`**, such as `*.toml`. A glob in `names` would make every name depend on the
  tree, so none could be bounded at load. Not chosen: `patterns` holds the names that match, and
  `names` stays plain.
- **errata's glob matcher for patterns.** `files:` matches against git's index, which lists no
  ignored file, and MSBuild's `obj` files are ignored build output that the tool still reads where
  they are. The matcher has no fold either. Not chosen.
- **The derived names written by the plugin into the build reply.** The build request carries the
  spec, not the entry's `file`, and adding it would still leave the run of bytes to match. Not
  chosen.

## Consequences

errata speaks protocols 1, 2 and 3; dropping one is a breaking change. A plugin whose tool searches
speaks 3 and declares its searches in each description it builds. An entry of such a plugin reads
files the config does not name; `errata list` prints the entry as written, so a reader learns the
searched names from the plugin's reference section. The `csv` and `hcl` plugins read only what
their entry names and stay on protocol 1. A tool's file named inside another file, such as ruff's
`extend` or pyright's `extends`, is not a search: its path is known only once the plugin has read
the first file, so the entry still lists it, and the plugin refuses a base that the request does
not hold.
