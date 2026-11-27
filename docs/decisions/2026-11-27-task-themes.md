# Decision: tasks are a few themes, about me

Date: 2026-11-27. Decided by the user, 2026-11-27.

## What the user asked
"Focus on really valuable tasks: tasks on me, and tasks I personally ask from
others. The fewer tasks (grouping) the better. It is not a task manager with
tens of detailed tasks and sub-tasks. It is only for reminding myself or
others about the bigger themes, which can contain several grouped items."

## Decisions
1. **Themes, not tasks.** One theme = one task with a short list of grouped
   items. Each item links to the message that proves it. No sub-tasks. New
   items about the same work join the open theme in the same chat.
2. **Three kinds, checked in code from who sent the message:**
   - `on_me`: I promised it, or someone asked me (a DM request; in a group a
     mention of me, a reply to my message, or my full name).
   - `asked_by_me`: my own message asks someone else.
   - `team_client`: in a chat marked as a client chat, a client's request to
     my team. Marked now: Sarde Support, Soft Landing Client, Tech/Ops Support.
     More can be marked later from the chat's info.
   Everything else is dropped.
3. **Value bar:** a theme must be worth a reminder in a week.
4. **Old tasks removed** (102, from one chat, old Ollama model).
5. **Auto-extract reads every allowed chat** (not hidden, archived or
   deleted), every 8 hours, only new messages. Before, it read circle chats only.
6. **First run:** all allowed chats, the last 60 days.

## Measured (before team_client), 7 labelled chats, Claude sonnet
10 themes with 18 items, where the labels had 37 tasks. 13 of my 15 labelled
tasks covered (87%). Sarde Support gave 0 themes (client requests to the team),
which is why `team_client` was added.
