# A search walks below a directory and reports the directories it names

[ADR 0030](0030-a-plugin-names-the-files-its-tool-searches-and-errata-sends-them.md) left `**` out
of a search's patterns, since no tool it was designed for needed one, and made a searched directory
refuse the entry, since errata sends no directory. Three plugins have since met layouts those two
choices cannot read. Helm renders every file below a chart's `templates`, so errata-ext-helm-template
(#88) refuses a chart with the `templates/tests` that `helm create` writes. Ansible reads
`group_vars/<group>` as every file below it when it is a directory, so errata-ext-ansible (#437)
would make such a group unknown. The cue command takes a `cue.mod` directory with no `module.cue` as
the module's root, and errata-ext-cue cannot see one, so it refuses reads that one could change
([ADR 0044](0044-the-cue-plugin-loads-through-the-files-errata-sent.md), the #419 review). The owner
decided on 2026-12-25 to add both to the protocol as their own ticket (#443). This record is that
design; [Protocol 8](../plugin-protocol.md#protocol-8) is the specification.

## A pattern's name `**`

A name of a pattern that is `**` alone matches any run of directories, none too, as in a
`.gitignore`. It stands last (`group_vars/**`, every file below) or just before the last name
(`templates/**/*.yaml`), once in a pattern. The two places cover Helm and Ansible, and a `**` further
up would make a pattern list every directory of the tree to find the names after it, which no tool
designed for needs.

errata walks below the directory, links followed as a read follows them, and sends each file whose
last name matches. What 0030 says of a pattern holds: every file is checked as an entry's file is,
the listing is whole or refused, and a sparse checkout or an index errata cannot read refuses it.

- **Bounded.** The entry's patterns match at most the 10000 files of a `files:` key and list at most
  the 1000000 entries of a walk, and the files fit in `max_bytes`, as before. A deep pattern also
  goes at most 64 directories below its `**`, and the walks of an entry's deep patterns enter at
  most 200000 directories together, the depth and the directories of errata's own walk
  (`core.DefaultWalk`). Past any of them the entry is refused, never cut short. The directories
  entered bound the walk's time: a directory two paths of links lead to is entered by each, so a
  diamond of a few dozen links doubles the walk at each level. The walk lists each directory and
  looks at each of its names from the directory itself, by its path with its links resolved,
  through the directories on that path, which it holds open as core's own walk does
  (`core.Descent`). A look then costs the name's own route and a comparison of the path's bytes,
  not a lookup for each directory on the way, and git's sparse index is asked of each directory
  above once. At the bound, a diamond of 18 levels below a chain of 40 links took 19 s of CPU on
  the slower build node, about 100 microseconds a directory, in line with the 26 to 30 s errata's
  own walk takes on the faster one, and 26 s and 33 s with the diamond placed 64 and 128
  directories deep: the cost still grows with the bytes of the resolved path, by about 0.55
  microseconds a directory for each directory of depth, but no longer with its square. Looked at
  from the root, as the first walk did, one directory at a depth of 128 cost 28 ms, and the bound
  94 minutes. A descent holds one descriptor for each directory of the path it stands in, at most
  2048, the most a path of 4096 bytes holds, and past that closes the shallowest. The walk's base,
  and every file it sends, are read from the root, through the chain of directories a Reader holds,
  64 of them open, so a read costs a lookup for each directory of its path, not the square (#452).
  Each name it lists is checked as a path before the walk goes down into it or sends it, a path that
  is no UTF-8 among those refused.
- **No loop, nothing outside.** A link that leads back to a directory the walk is below is refused
  as a loop before the depth bound is reached, so the message names the link. A link out of the
  repository is refused as a read of one is. A link to another directory of the repository is
  walked, and its files are sent under the link's path, as 0030 sends a file two paths lead to.
- **One order.** The files of one deep pattern in one directory of the search are sent sorted by
  the bytes of their paths, so a walk `up` sends them level by level. The plugin still finds the
  tool's order itself, and a fixed order keeps the request, and so the plugin's answer, the same on
  every file system.
- **Nothing passed over.** errata's repository walk passes over directories such as `vendor` and
  `.git`. A deep pattern does not: it stands for the tool's read, and Ansible or Helm reads such a
  directory where it lies. Sending a file the tool would not take is safe, since the plugin passes it
  over; leaving one out would be a wrong value.

## A search's `dirs`

A search gains `dirs`, names errata looks at in each directory of the walk as it looks at a stop
name, and an extract request gains `dirs`, each such path that is a directory. A name `names` holds
too is sent when it is a file and reported when it is a directory, so a plugin can tell the three
cases of a `cue.mod` apart: a file, a directory, and nothing. A name of `names` alone that is a
directory still refuses the entry, so no plugin of protocol 3 to 7 reads differently.

## Considered options

- **Every name of `names` may be a directory, reported in the request.** It needs no new member of
  a search, but a plugin that moved to protocol 8 for `**` alone would read each directory its
  names meet as absent, a wrong value, where today it is refused. Not chosen: a plugin opts in name
  by name.
- **Send the directory's listing in place of a pattern.** A plugin would then ask for each file in a
  second round, and errata has one request per entry. Not chosen.
- **`**` anywhere in a pattern, and several of them.** No tool this was designed for needs it, and
  each would make a pattern list more of the tree. Not chosen; a later protocol can widen it.
- **The walk's order, each directory's entries sorted and a directory at its place among them.**
  It is as deterministic and cheaper by one sort, but harder to state, and Ansible's order is
  neither. Not chosen.
- **A compatible extension of protocol 7.** The versions rule ([plugin
  protocol](../plugin-protocol.md#versions)) says a member added or given another meaning is a new
  version. An errata of protocol 7 decodes a search strictly and would refuse `dirs`, and it reads
  `group_vars/**` as the names of `group_vars` alone, refusing its directories: a plugin of 7 could
  not tell which errata it ran under. So this is protocol 8.

## Consequences

errata speaks protocols 1 to 8, and serve answers 8, so a plugin moves to it by adding 8 to its
Kind's `Speaks`. `sent.Files.Dir` finds a request's `dirs` as `NotDir` finds its `not_dirs`, and
accepttest sends them with `WithDirs`. No plugin speaks 8 yet; #437, a #88 follow up for Helm's
`templates` subdirectories and errata-ext-cue (#419) are to move to it, each with ground truth from
its tool. The change to `wire` and `serve` changes every plugin's executable, and so its checksum.
