# Pending is a verdict for drift the reconciler has not settled

A live rule compares the files with the running system. Right after a push, the running system
still holds the last commit's objects, and a reconciler such as Argo CD applies the new one a minute
later. A live rule that runs in that minute finds drift, and none of the three verdicts says what
it found. True would vouch for a sync that may still fail. False would report as an erratum what
the reconciler repairs on its own. Unknown fails every run that starts right after a push, since an
unknown fails the run ([ADR 0001](0001-an-unknown-fails-the-run-without-being-an-erratum.md)).

Pending is a fourth verdict for that case, beside true, false and unknown (owner, 2026-12-05).

## What makes a rule pending

Only a live rule can be pending, and only when its values make it false. An extractor that read
values from a live system whose reconciler has not settled them returns them in a
`check.Unsettled`, with the reconciler's state. The rule compares those values as it compares any
other extractor's, after the same bounds. When the rule is then false, `rule.Run` judges it again
with the unsettled values set aside, and makes it pending only when it is not false then; its
message is the reconciler's state, one line for each such extractor, then the rule's account of
the values. A rule the values make true stays true, since the claim holds whatever the reconciler
does next. An unknown stays unknown, and a rule of another scope keeps its false: only a live rule
reads the running system's reconciler.

A false that the other extractors give without the unsettled values stays false, an erratum the
reconciler will not repair (owner, 2026-12-06). Setting the values aside means, for each kind of
rule:

- **agree** compares the entries of the other extractors alone. Their values differing keeps the
  rule false. A rest with one value, or none, has nothing to compare and is not false, so the
  rule is pending; this holds too when the rest is empty because an extractor that `allow_empty`
  lists came back empty.
- **assert** is evaluated with each unsettled extractor, and its `by_file`, unknown (CEL's
  partial evaluation). `&&` and `||` decide on one operand whatever the other is, so
  `repo == ["3"] && live == repo` with `repo` at `4` stays false. A value the unknown extractors
  decide is unknown, and an evaluation that fails is not false either; both make the rule pending.
  An extractor that `allow_empty` lists and that came back empty is an empty list here, as in the
  first evaluation.
- An extractor that reads an unsettled extractor's values is set aside with it, since its values
  came from the unsettled read.

The state the provider reports for the object's reconciler says when it has not settled a read
(#23). This record adds the verdict and its way in alone: the `live` extractor of a kubernetes
entry holds a function that reads that state from the objects it read, and returns
`check.Unsettled` when it names one. No provider reports it yet, so no rule is pending until #23
builds that function.

## How a pending rule passes or fails

A pending rule is no erratum, since the claim was not shown false: the reconciler may still repair
the drift. It passes the run, exit code 0. `errata check --fail-on-pending` makes it fail the run
with exit code 1, as `--fail-on-skip` does for a skip. A deploy job that must not pass until the
live system matches the files sets both.

This differs from ADR 0001 on purpose. An unknown fails the run because errata could not test the
claim, and a suite that passes on what it could not test passes on a subset. A pending rule was
tested: errata read both sides and knows which reconciler will act on the difference, and when. A
merge request pipeline that runs while Argo CD syncs the last merge should not fail on that sync,
and the job that needs the sync finished asks for it with the flag.

Each output carries pending as a result of its own. The text report prints it as `PENDING` with
the reconciler's state, and counts it (`0 errata, 0 unknown, 1 pending.`); the count is named only
when a rule is pending, so the summary of every other run reads as before. JUnit writes it as
`<skipped>` with a message that starts `pending: `. SARIF writes it as a result at level `note`,
whose properties hold `verdict: pending`, since a level alone would not tell it from another note.
Under `--fail-on-pending`, JUnit writes it as an `<error>` and SARIF raises its result to `error`,
so each output fails where the exit code does.

## Considered options

- **False.** The output would call an erratum what Argo CD repairs within a minute, and a team
  would learn to rerun the job, which is how a suite stops being read.
- **Unknown.** It fails every run that starts right after a push, and says errata could not tell
  when it could.
- **A skip with the reconciler's state as its gap.** A skip means the run lacked the live system,
  and errata read it here. It would also mix two reasons under `--fail-on-skip`, which a CI job
  that has no cluster sets for another purpose.
- **Any false an unsettled read takes part in is pending.** A rule false on its settled values
  alone would pass the run without `--fail-on-pending`, so an erratum the reconciler will never
  repair would hide behind the sync. Not chosen (owner, 2026-12-06).
- **Pending fails the run by default.** Every merge request pipeline after a merge would fail for
  the minute Argo CD takes, which is unknown's fault again. Not chosen (owner, 2026-12-05).

## Consequences

Exit code 1 now also covers a pending rule under `--fail-on-pending`. A run without the flag that
finds only pending rules exits 0, and a CI job that wants the live system settled must set it. A
witness loads only on scope `repo` (ADR 0015), so no witness can be pending; the engine would read
any verdict but true and false on a witness as unknown.
