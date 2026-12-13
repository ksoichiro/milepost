# Refine: a shared policy on what the owner is not asked

## Problem

Blanks (`**[TBD: ...]**`) that Refine leaves in tasks look alike across
projects. Many ask for something the implementer can look up, so the owner
only confirms them, and the weekly analysis (see
`2026-11-07-fuda-refine-analysis-design.md`) proposes one project-specific
rule per question. That does not scale: the pattern is "asks what it can look
up", not any single question.

## What production showed

Source: the blanks still open in the tasks of fuda and three other projects
of the owner (about 120 labels, read through the MCP server on 2026-12-01). Answered and removed
blanks, the `refinements` table and `refine_suggestions` could not be read
from the agent sandbox (the API token lives in the keychain), so this sample
leans toward questions the owner did not answer. Treat the shares as rough.

| Class | Share | Typical examples |
|---|---|---|
| State at the time of a failure, or the environment of a repro | about 25% | browser and version, IME, fuda commit, frequency, DevTools log, `latest.log` location, which operation stopped in an overnight run |
| A fact the repository, fuda or a pull request holds | about 15% | what a pull request changes (Dependabot or not), a linked task's ID, where an instruction is written, which projects use a script, which pattern exists |
| A technical choice the owner does not see | about 15% | SQLite or JSON for storage, library or hand-written dictionary, paging or a higher limit, which layer implements it |
| A choice the owner must make (behavior, scope, wording, values) | about 45% | where a screen goes, which events a webhook sends, names of buttons, boss stats |

About 40% of the blanks fall in the first two classes and about 15% more in
the third, where a recommendation in the body is enough. Only the last class
needs the owner.

## Decision

Where the policy lives: **built into the refine prompt** (`askPolicy` in
`internal/refine/policy.go`, rendered into `prompt.tmpl`). It reaches every
project at once, needs no setting or screen, and a rule found by analysis is
promoted by editing one constant. A server-wide setting (a fourth layer next
to project instructions, work kinds and learned rules) and a cross-project
analysis were left out. Revisit a setting if the project-specific remainder
turns out large.

The policy says, in short:

1. Write a blank only for what only the owner knows or decides.
2. A fact that the repository, comments, related tasks or a pull request hold
   is stated with its source or written as a step for the implementer.
3. The state at the time of a failure is written as steps to collect it.
4. A technical choice that does not show to the owner is compared in the body
   with a recommendation, not asked.
5. When unsure, look in the repository and the task before asking.

## Analysis prompt

`analyze.tmpl` receives the same text as `<builtin_rules>` (`AnalyzeInput`
needs no new field: `analyzePrompt` fills it from `askPolicy`). It must not
propose a question the policy already forbids, and when blanks repeat because
Refine asked for something it could look up, it words the suggestion as a
general rule and says so in the rationale.

## Learned rules

Approved learned rules of FUDA that only restate the policy are redundant.
The owner removes them in the project's Refine settings. They are not deleted
automatically, because a rule that is also project-specific should stay.
