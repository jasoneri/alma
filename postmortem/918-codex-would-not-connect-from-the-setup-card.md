# 918: Codex would not connect from the setup card

- **Shipped in**: every version until the one with this fix
- **Reported by**: yangxu52 on GitHub (#1292)
- **Seen in**: the onboarding events added in 0.4.3286

## What people saw

The quick setup card found Codex on the computer and offered "Use". On Windows
nearly as many people had it fail as got it connected. The card only said that
something went wrong.

## Causes

1. **No npx.** Codex, Claude Code and many MCP servers start through `npx`.
   Alma ships Node, but left npm and npx out of the package. A computer with
   Codex from its own installer has no npx, and the start failed within a
   second. In #1292 there was one, another program's stand-in, which only
   printed that Node was missing.
2. **A 178 MB download inside a 90 second limit.** The Codex adapter brings a
   whole second Codex along. On an ordinary connection the limit ended the
   download, the cache was thrown away, and the next try started from nothing.
   The desktop client gave up after two minutes by itself as well.
3. **The reason was lost.** The event's reason was "other" for all of them,
   and the message on the card was the technical one.

## Fix

- `runtime/own-npx` in the package: npm's npx on Alma's Node, last on PATH, so
  a person's own npx still goes first. One that can't start anything is
  remembered (`~/.alma/npm-cache/broken-npx`) and passed over from then on.
- With a Codex on the computer only the adapter is fetched (34 MB), and it runs
  on that Codex. One too old for the adapter gets the whole install as before.
- The limit counts silence, not the download: it ends when nothing has come in
  for 90 seconds.
- `GET /api/providers/:id/models/fetch/progress` says how much has come in;
  the card and the provider's page show it, and the card has Cancel.
- The failure carries a reason (`sign_in`, `download`, `timeout`,
  `no_program`, `exited`), and the card says it in plain words.

## Two mistakes the unit tests did not see

Both came out in a run of the real package with no Node and no npx on PATH.

- The folder was first called `runtime/npx`. `runtime/` is the first folder on
  PATH, and the lookup for a program took any path that exists, so it ran the
  *folder*. Every first start failed once before the fallback. The lookup now
  skips folders, and the folder has another name, for lookups that are not
  ours.
- An agent that answers "sign in first" counted as a failed start, so the npx
  that had just started it was not remembered as the working one.

## Lessons

- A tool the app starts by name (`npx`, `git`, `python`) is a dependency of
  the package. Check the package on a computer that doesn't have it.
- A time limit around a download has to follow the download.
- An event with the reason "other" says that we don't know. Give the reason
  its name where the error is made.
