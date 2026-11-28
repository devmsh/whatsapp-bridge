# Tasks UX revamp — review, decisions, plan

Date: 2026-11-28. Status: decided by the user, being built.

## Scope (decided by the user, 2026-11-28)
The Tasks page (filters, list, detail), review of new tasks, and the tasks of one chat
(a group or a DM). Other places (Focus mode, briefing, info cards) only get the new
names and the kind badge, no redesign.

## Why (review findings)
- The kind of a task (on me / asked by me / team client work) is decided during
  extraction and then lost: no column, not in the API (`internal/db/tasks.go`,
  `extract/pipeline.go`). So the page cannot filter by it. This is the user's main ask.
- "Assigned to me" compares with the device JID (`Explorer.tsx`), which has a device
  suffix and ignores the LID, so it misses tasks.
- All 264 tasks are `pending_review`. The only accept/reject UI (`TasksPanel.tsx`) is not
  used anywhere. Review never happens.
- The detail shows the grouped items as a plain notes box, and the `evidence` messages
  (where the task came from) never render (missing from `ROLE_ORDER`).
- No polling: new tasks appear only after an action. Must use `usePoll`.
- Parent/child code is dead: 0 tasks have a parent (themes have no children).
- "New today" means "last 24 hours" and includes done tasks; raw values ("in_progress")
  show in selects.
- In a chat there is no list of its tasks: only a count in the info card.
- Data (live, 2026-11-28): 265 tasks; open 116 on me, 128 asked by me, 5 team client;
  45 have a due date; 61 origin chats; about 1.9 items per theme.

## Verdicts
| Place | Verdict |
|---|---|
| The idea (a few themes: on me / asked by me / team) | keep |
| Sidebar filters | rebuild around who must act |
| Tasks list | revamp (kind badge, person, items, quick actions, polling) |
| Task detail | revamp (items as a checklist, evidence messages, requester) |
| Review (TasksPanel) | merge into the list as a "Not a task" button; delete TasksPanel |
| Tasks of a chat | new: a panel in the chat |
| Parent/child cluster code | remove |

## Decisions (decided by the user, 2026-11-28)
1. Filter names: **On me / Asked by me / Team (clients)**, then Done and Not a task, and
   circles at the bottom.
2. Review: **no queue**. Every task shows in its list. A **"Not a task"** button removes a
   wrong one (review_status rejected, kept as a training label). Acting on a task (done,
   edit) accepts it.
3. "Asked by me" is grouped **by person** by default, so all items for one person can be
   reminded at once (Remind drafts a WhatsApp message, never sends by itself). Request
   date grouping and newest/oldest sort stay available everywhere.
4. Each group and DM shows its tasks: tasks made in that chat, and tasks with a linked
   message in it (user request, 2026-11-28).

## Plan
| # | Step | Size |
|---|---|---|
| 1 | Data: store `kind` on tasks (set in persist; migrate old rows by the same rule); API returns kind, requested_at, owner and requester names, chat name; `?kind=`, `?chat=` (origin or linked) filters; a correct "me" check (own JID + LID) | M |
| 2 | Design: mockup of the new Tasks page, detail and chat panel (desktop, narrow, dark + light, RTL text, empty/loading/after-action states); user approves | M |
| 3 | Sidebar + list + detail build, polling, "Not a task", Remind per person | L |
| 4 | Chat panel: tasks of the open chat, from the chat header | M |
| 5 | Remove dead code: TasksPanel, parent/child, cluster button and endpoint | S |
| 6 | Visual check on seed data, screenshots, compare with the mockup | S |

## Out of scope
Focus mode, briefing and info-card redesign; extraction quality (separate work); a
golden-set or embedding change.
