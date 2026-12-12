# A live rule lists each provider its entries read

[ADR 0023](0023-a-provider-is-a-plugin-that-speaks-protocol-2.md) has a check name one provider,
and a live entry hold the same provider as its rule. Some facts span two systems, and the drift
between them is what the rule is for: a host daemon configured with a cluster Service's address,
whose install script dies when the address is stale; a host's kernel package and the
`kernelVersion` its Node reports (#356). One provider per rule cannot state either. So a rule of
scope `live` may hold `live` entries of several providers.

## The rule lists its providers

`provider` takes one plugin's name, as before, or a list: `provider: [baremetal, kubernetes]`.
Each `live` entry still names its own provider, which must be in the list, and each provider in
the list must be read by at least one entry. A list names no plugin twice, and a list of none is
refused rather than read as the key left out. Only a rule of scope `live` takes more than one: an
applied rule predicts through one plugin, and a program check reaches its system itself.

The list keeps ADR 0023's reason for the key: the check alone says what it needs, so the engine's
plan, the skip line, `errata list` and the plugins the load opens read one key, without walking
the entries. A config of one provider loads as before. `errata list --format json` writes the key
as a list always, one name as a list of one, so a consumer decodes one type whatever the config
wrote; that changes the type of a value consumers already read, so the listing's version goes to 2.
A repo check, which names no provider, still has no `provider` key there.

## Half a comparison is no claim

The rule runs only when errata reaches every provider it lists. When one is not installed, or
provides other operations, the rule is skipped, and the gap names each such plugin in the order of
the list and no plugin it reaches. When errata cannot run one of them (a build that differs from
its pin, say) the rule is unknown, whatever another lacks, since an unknown fails the run and a
skip does not. These are settled before any entry reads: a provider that is not installed makes
the rule not runnable here, so it is skipped with no read at all, and a problem on the other side
waits until that provider is installed.

At run time each entry reads through its own provider. A read that reaches no system stops the
later reads of its own provider, of the repository, and of whatever needs their values, but the
other provider's entries still read. When one of them has a problem that makes a rule unknown
without the gap (it fails, replies nothing as a kubernetes entry that selects no object does, finds
no value `allow_empty` does not list, or returns a not literal value `skip_not_literal` does not
list), the rule is unknown and names the problem and the gap, as a host list of #349 with one host
gapped and another failed is. A failed read of the repository, or of the provider that gapped,
leaves the rule skipped, as when the first gap stopped a rule of one provider; that predates this
ADR and is unchanged. In either order of the entries the result is the same. When no read of
another provider had a problem the rule is skipped, with each plugin's gap, which the plugin host
words with the plugin's name. Neither side alone ever makes the rule true or false.

## Pending, and the wait, follow the side that has a reconciler

A host has no reconciler, and the kubernetes side may be pending. Nothing new is needed: ADR 0032
sets an unsettled extractor's values aside and judges the rest, so a host's file that differs from
a Service Argo CD has not synced leaves the host's values alone, with nothing to compare, and the
rule is pending. A host value that is false on its own stays false. `--wait-for-reconciler` waits
on what each read reports it awaits, and only the kubernetes read reports a reconciler.

## Witnesses

ADR 0037 lays out a fixture by entry, below `_live/<provider>/<entry>/`, with the entry's own
provider. A rule of two providers records one reply per entry, each below its own provider's
directory, and `errata plugin record` writes both. The layout does not change.

## Considered options

- **Each entry's provider decides, and the rule's key is dropped on a live rule.** Nothing is
  written twice. But a live program check, which has no entries, still needs the key, so the key
  would be required on one live kind and refused on another; every live rule written today would
  have to drop it or keep a key that means nothing; and the plan would derive the providers from
  the entries, where a provider read only by an entry that fails to build would drop out of the
  plan in silence. Not chosen; it stays possible later, since the list and the entries already
  agree by rule.
- **Skip the side that gaps and judge the other.** Half a comparison would read as the rule
  holding. Not chosen.
- **A gap stops every read after it.** A failed read on the other side would be hidden behind a
  skip, which passes the run, or never read at all, by the order of the entries alone. Not chosen.
- **`errata list` writes a string for one provider and a list for several**, as the config does,
  and keeps version 1. A consumer that decodes a string fails on the whole listing the day one rule
  lists two. Not chosen.
- **The rule-level gap prefixed with the provider's name.** The plugin host already names the
  plugin in every gap a plugin replies with, so the prefix would say it twice.

## Consequences

The `provider` key of a check takes a list, and `errata list --format json` writes `provider` as a
list for every check that names one, at version 2: a consumer that decoded a string must read a
list. A check's gap can name two plugins.
