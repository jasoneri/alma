# 919: Codex would not connect from the setup card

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

## Four more that only real Windows showed

The same walk on Windows, in a folder with a space in its name:

- `%~dp0` in a `.cmd` that is found on PATH and called by its bare name in
  quotes is the *current* folder (npm/cmd-shim#10). Our `npx.cmd` looked for
  Alma's Node beside whatever folder it was called from. Inside a `CALL`ed
  label it is the script's own folder, which is how npm's own scripts do it.
- npx gives the program it runs to a shell without quotes. Alma's Node in
  `C:\Users\First Last\…` failed, and only the 178 MB install was left. It is
  quoted now, and on Windows found on PATH as `node`.
- A folder listing says a file that is still being written has 0 bytes, so the
  card showed no progress. Each file is asked for its size.
- Ending the agent ended the `cmd.exe` its `.cmd` ran in, not the npm below it:
  a download that was called off went on. The whole tree is ended now
  (`ai/acp/proc_windows.go`), for every agent that fails to start.

## Lessons

- A tool the app starts by name (`npx`, `git`, `python`) is a dependency of
  the package. Check the package on a computer that doesn't have it.
- A time limit around a download has to follow the download.
- An event with the reason "other" says that we don't know. Give the reason
  its name where the error is made.
- Scripts for Windows get run on Windows, called the way the real caller calls
  them, from another folder, with a space in the path.

## The same network, one button over (alma-releases#1209)

"Install Codex" failed with `timeout` for the same reason: a fixed limit on a
download whose length nobody knows. Codex's installer gives its first address
300 seconds, then starts from zero at GitHub; ours ended the whole run at ten
minutes. `RunInstaller` now asks, at the limit, whether anything still moves
(new files growing, output), and ends only `installIdle` after the last of it.
On a Mac it had also never seen the download: a bare `mktemp -d` there ignores
`TMPDIR`. A limit on a download belongs on its standing still, not on its
length.

## Two broken ones, found by CI

After the first release the test for a broken npx went red on CI, which has an
npx of its own in `/usr/local/bin`. That folder is looked in before `PATH`, so
the test's shim was not the first one: the test wasn't closed off from the
machine, and neither test Mac has an npx there. Closing it off showed a real
gap. With the first npx marked as broken, a Mac or Linux computer went on to
the next one it found, and only the connect test tries a second way: with two
broken ones Codex connected and the first message failed. Alma's own is used
now as soon as the one found is broken, as on Windows already.
