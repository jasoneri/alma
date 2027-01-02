# 920: A finished thread stayed "working" for its lead

Reported in GitHub #1867 (Windows, 0.4.3290): a thread started with `alma lead
spawn --agent alma` ended its turn and its report was there to read, but `alma
lead status` kept saying `working` and the lead was never told. Three others of
the same batch were fine.

## Cause

A lead reads a thread's state from `GET /api/threads/:id/run-status`, which says
`running` while a command the thread started is still running in the background.
Two things could keep that so for good:

1. **A stopped command that never closed.** A background shell ended only when
   its process was gone *and* its output was closed. A child that outlives the
   kill keeps the output open (Git Bash's children are not in the tree
   `taskkill /T` ends; on a Mac or Linux, one in a session of its own), so the
   shell stayed `running`. The call in the foreground had a limit for this
   (`bashKillGiveUp`); the background path had none.
2. **A healthy command left running.** With a dev server still up, the turn was
   over and the thread still counted as at work, with no end to it and nothing
   said to the lead.

Which of the two the reporter met is not known: the report doesn't say what the
thread had started.

## Fix

- `bashShell.giveUpLater`: a force-killed shell counts as ended 5 s later
  whether or not it closed. `finalize` runs once.
- `leadHost.AlmaStatusOpt`: when a background command is all that keeps a thread
  busy and its turn ended 5 minutes ago (`leadLeftShellAfter`), the lead gets
  the state the turn ended with. The report says that a command still runs.
  Inside the 5 minutes nothing changes: a test run about to end resumes the
  thread, and its report comes after that.

## Lessons

- "Still running" that depends on a pipe closing needs a limit after the kill,
  on every path that kills.
- A state someone waits on must not rest on something that may never end. Say
  what is known (the turn is over) and add what still runs.
