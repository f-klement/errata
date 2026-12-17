# A witness of a live rule reads the replies its fixture records

[ADR 0015](0015-a-check-names-witnesses-on-which-it-must-report-false.md) let a check name
witnesses, fixtures on which it must report false, and kept them off live checks: "files cannot
stand in for a live system". A provider's reply is files, though: for `baremetal` the one file read
under its path, for `kubernetes` each object at `<apiVersion>/<kind>/<namespace>/<name>.json`
([ADR 0023](0023-a-provider-is-a-plugin-that-speaks-protocol-2.md)). A repository that holds every
repo check to a witness could not hold its live rules to the same rule, so a host rule whose regex
never matches, or whose assert is true of any reply, passed forever (#350). So a rule of scope
`live` now takes `witness`, and its fixture records the replies its provider would send.

## The layout

```text
.errata/witness/<name>/<repository files the rule reads>
.errata/witness/<name>/_live/<provider>/<entry>/<reply path>
.errata/witness/<name>/_live/<provider>/<entry>.none
```

A reply is matched to its entry by the entry's name under `extract`, not by the reply's path
alone. Two entries of one rule can read the same path on two hosts, `proc/cmdline` of `nas1` and
of `nas2`, and the reply's path names no host; two kubernetes entries can select overlapping
objects with different paths read in them. The entry's name is unique in its rule and holds no dot
or glob character (`check.ExtractorName`), so `<entry>/` and `<entry>.none` name no other entry's
reply. `<provider>` repeats the entry's provider: it costs one directory and tells a reader of the
tree whose reply it is, without the config. A rule of two providers
([ADR 0038](0038-a-live-rule-lists-each-provider-its-entries-read.md)) records each entry's reply
below its own provider's directory. `_live` keeps
the replies apart from the repository files the fixture holds beside them: on a witness every read
of the repository's files, a glob, a walk, a listing or a read of one file, passes over `_live` at
the fixture's top, and only a live entry's read of its reply lists it. A glob such as `**/*.json`
would otherwise read a reply as a repository file, and the witness would hold on that rather than on
what the live entry read.

`<entry>.none` records a reply of no file. git commits no empty directory, and `read: {exists:
{}}` reads a reply of no file as `false`, so a fixture needs a way to say it. An entry whose
directory and `.none` are both missing is unknown, naming the entry: a reply left out shows
nothing, and reading it as a reply of no file would hold an `exists` witness on nothing.

### A host level, when an entry reads several hosts

#349, an entry read on every host of a list, needs a reply for each host of one entry. Its
fixture adds one level below the entry for such an entry alone (#371):
`_live/<provider>/<entry>/<host>/<reply path>` and `<entry>/<host>.none`. Whether the level is
there is decided by the entry's form in the config, a list of hosts or one `host`, and never by
what the directory holds, so a host named `etc` cannot be read as a reply's directory. An entry of
one host keeps the layout above unchanged, and no fixture written before moves.

The host is written with each byte other than an ASCII letter, a digit, `-`, `_`, `.` and `@` as
`%XX` (`check.HostDir`), so `ssh://admin@nas1:2222` is the one name
`ssh%3A%2F%2Fadmin@nas1%3A2222`. The plan was `url.PathEscape`, which keeps `:` (a drive on
Windows), `*`, `?` and `[`; the reply's directory is a glob's literal prefix, so a host `*` would
have read every host's reply. A host that comes through `hosts: {from: ...}` is a value of a
repository's file, which on a witness no plugin has checked, so a host is refused, and the
witness unknown, where its directory would not be its own: empty, `.` or `..`, a trailing dot,
which Windows drops, a trailing `.none` in any case, which is another host's reply of no file, a
name past 255 bytes, or two hosts of one entry that differ in case alone, which macOS and Windows
open as one directory. `record` refuses the same hosts before it writes anything.

A host whose directory and `.none` are both missing is unknown, as a missing entry is, and the
entry is then incomplete, as one host that cannot be read on the live system makes it. On a
witness the plugin is not asked about hosts from another extractor either. `record` clears an
entry's directory once, then writes each host's reply, so one host's reply never takes another's
place, and a host no longer read leaves no stale reply.

## The witness asks no provider

On a witness each live entry reads its recorded reply from the fixture, through git's index as
every read of a fixture does, and the plugin is not called: not when it is missing, not when it is
installed and could reach the system. The engine plans a check's witnesses whether the check itself
ran, was skipped for its provider or was unknown for a provider errata cannot run, so CI, which
holds no ssh key and no kubeconfig and skips its live rules, still runs their witnesses. A witness
that asks its plugin would be skipped where the plugin is missing and, where it is installed, read
the live system and hold or fail on what the system holds today, which is no planted break.

The recorded reply goes through the entry's own reader as a provider's would, and the checks of a
reply hold: a kubernetes object must be one JSON object at its reply path, and one the entry
selects (`provider.Query.Check`); the files of an entry come to at most its `max_bytes`; a symlink
is refused. Each refusal makes the witness unknown. A reply committed at the wrong path would
otherwise be a reply of no object, and an object of another name one the rule never reads.

A witness whose check is skipped on the fixture, as a rule with a `rendered` entry is where its
plugin is not installed, is unknown, naming the gap: it ran nothing there, so it showed nothing.

## Pending is not witnessed

A recorded reply carries no reconciler's state, and a witness judges the objects as they stand:
it is never pending. A witness shows that the rule can be false. A pending verdict says the rule
would be false but for a reconciler that has not settled, which leaves that open, so a witness
pending on a recorded reconciler would be one more way for a witness to pass on nothing. Recording
the reconciler's facts beside the objects is possible (protocol 4 carries them), and can come when
someone needs to witness the reconciler model itself; nothing asks for it yet.

For the same reason `pinned` and `orphans`, which read several replies for one entry, or a
reconciler's own list, are unknown on a witness, and `record` refuses them. An entry with `hosts`
also reads several replies, but each is one read of its own host, which the host level records.

## `errata plugin record`

`errata plugin record <check-id> --witness <name>` runs the rule once against the live system, with
a recorder in its context, and writes the reply each live entry read into the fixture, so nobody
writes a reply's layout by hand. It replaces what the fixture recorded for those entries and leaves
the rest. Unedited, the fixture holds the system as it is, so the rule holds there; the user plants
the break. It writes only replies: which repository files a rule reads is each reader's to know,
so the user copies those. A rule that is skipped or unknown on the system records nothing.

A fixture is committed, so a reply is published with the repository. `record` refuses an object of
kind `Secret`, of any group, since its reply holds the Secret's data; a user who must witness a rule
over a Secret writes its fixture by hand. It cannot know what else is sensitive, such as a file a
host entry reads with `sudo: true`, so the reference says a fixture is committed and to review it.

## Considered options

- **The reply's path alone, `_live/<provider>/<reply path>`.** Shortest, and enough for one
  kubernetes entry, but two entries of two hosts that read one path collide, and #349's fan-out
  could not be laid out at all.
- **A manifest file of replies per fixture.** One file to edit, but a reply would no longer be the
  file the provider sends, so `record`'s output and a hand-planted break would differ in form.
- **Call the plugin on the witness with a replayed reply.** It would need the plugin installed in
  CI, and a plugin that ignored the replay would read the live system unseen.
- **Witness pending verdicts now.** See above: not until a fixture can say why it is pending.

## Consequences

Every live rule can carry its own planted break and be held to it in CI. `witness` loads on a rule
of scope `live` and still not on a live program check or an applied check, whose replies no fixture
records. A witness of a live rule costs no plugin call; one with a `rendered` entry still needs that
plugin installed where it runs. The names `_live` at a fixture's top and `<entry>.none` beside an
entry's directory are reserved in a live rule's fixture: its witness's reads of the repository's
files pass over `_live`. A repo check's witness reads its fixture whole.
