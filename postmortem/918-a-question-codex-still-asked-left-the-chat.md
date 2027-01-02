# 918: A question Codex still asked left the chat

2027-01-03 · X (@Puremilk_chun) · Herdr chats with Codex, desktop, phones and server

## What happened

Codex can ask its questions without stopping (`request_user_input_async`): it
works on, and the question waits folded under its input box ("? 2 questions /
⇧← to answer"). Since 0.4.3291 Alma shows that question as a card. The card
went away by itself after a while, though the terminal still asked, and the
question could then only be answered in the terminal. The card's button says
「回答问题（⇧←）」, and pressing ⇧← did nothing.

## Cause

1. The server knew of the question from the end of Codex's session file only,
   the last 256 KB. Codex went on working, its output pushed the question out
   of that end, and the pane went back to "working".
2. The desktop and the phones also see the question on Codex's screen. But
   they let that lose to the chat's word that the agent is at work, a rule
   made for agents that stop to ask. With this question Codex is always at
   work, so once the pane said "working", the card went.
3. The desktop's key handler for cards gave up on any key with a modifier, so
   the key the card itself names was never looked at.

## Fix

- The server remembers that Codex's screen shows such a question
  (`CodexQuestionWaits`, Go and Node) and keeps the pane at "blocked, asks"
  for as long as it does, however far the session file has grown.
- On every client a question Codex asked while it works on keeps its card for
  as long as the screen shows it, whatever the status and the chat say.
- ⇧← opens the question, from the composer while it is empty and from the
  card. With words in the composer the keys still select text.
- The card stands where the working bar was, and Stop went with that bar: the
  folded question's card now has its own Stop. The phones no longer name a
  key they don't have.

## Checks

- Real Codex 0.180.0 in a throwaway home, its model a stand-in that asks: the
  folded question stays on the screen for as long as it waits, and goes when
  it is answered or dropped and at the turn's end.
- Server: the session file grown by 300 KB, and by 600 KB so that the turn's
  start is out of reach too; the pane asks until the screen stops asking.
- Desktop: `TestCodexQuestionStays`, `TestCodexQuestionShiftLeft`. Phones: the
  same screens read the same way.

Not covered: after a restart of Alma with the question already out of the
file's end, the list of agents says "working" until that chat is opened. Not
tried by hand on Windows, where the report came from.

## Lesson

A rule about when a question is over ("the agent is at work") holds only for
agents that stop to ask. For one that asks and works on, the thing that knows
is the screen that shows the question. And a card that names a key has to take
it: test the words on the button, not just the button.
