# Circles and Focus mode revamp: decisions and plan

Date: 2026-11-28. Status: built and live (main 24d8819); data cleanup applied.
Full review (verdicts per place, evidence, screenshots): `REVIEW.md` in this folder.

## Scope (decided by the user, 2026-11-28)
Every circle and Focus mode place: the Circles page, the circle view, Focus mode (switcher,
stream, profile, tasks), the circle chip on chats, circle settings, recommendations, Unassigned,
and the circle filters in Tasks, Meetings and the chat list.

## Why (short)
- Focus is a full-screen "app inside the app": no rail, no URL (Back leaves the app), every
  entry opens the Manage panel on top, opening a task or a chat's tasks throws you out, Escape
  does nothing, and on a phone you cannot exit.
- A circle shows the wrong tasks: Focus hides 68 of 71 open tasks (accepted-only filter); one
  person in 17 circles copies the same 22 tasks into 16 circles; BIV shows 2, 22 and 0 tasks in
  three places.
- Meetings are not part of a circle (Focus shows 0 of 271 links; no circle filter in Meetings).
- Too many places for one job: 3 tree builders, 4 flat circle lists, 2 add/remove pickers,
  circle info in 3 places.
- A chat does not tell you its circle (hidden under the ⋮ menu).

## Decisions
1. **A circle is a normal page inside the app** (decided as a default: it is the "full revamp"
   the user asked for). The rail never disappears. Every circle has a URL (`#/circles/<id>`);
   Back, Forward and reload work. "Focus" becomes a switch on the circle page (first version: it
   opens the circle page and shows "Focus: <circle> · Exit"; a scope filter over the whole app
   comes later).
2. **A parent circle shows its sub-circles' content by default**, with an "include sub-circles"
   toggle. One rule in every place (the Tasks filter is fixed to match; the rest already rolls up).
3. **Which tasks belong to a circle (decided by the user):** an AI classifier decides; when it is
   not sure, the task stays unclassified. Sure cases without AI: a task from a group chat that is
   a member of a circle belongs to that circle; a task from a DM that is "fully" in one circle
   (decision 4) belongs to that circle. Tasks from shared DMs, and tasks from chats in no circle,
   go through the classifier (task text + chat + the person's candidate circles), and only a
   confident answer sets a circle. Manual pin of a task to a circle stays possible.
4. **DMs: "fully in a circle" vs "shared" (decided by the user):** a person who appears in the
   groups of only one circle is fully in that circle: their DM and its tasks and meetings belong to
   it. A person who appears in several circles is shared: their DM belongs to no single circle,
   and each task or meeting from it is classified one by one (decision 3). Contacts the user added
   to a circle by hand stay; contacts that were added automatically with a group are not stored
   any more: the DM's circle is computed from group overlap. A one-time cleanup of the 414
   auto-added contact links runs only after the user sees and approves the list.

## Rules to keep
- Unassigned stays computed, never stored.
- `usePoll` for every refresh (battery).
- Hidden, archived and deleted chats stay out of AI and counts; hidden chats never show in a
  circle while locked (4 hidden chats are circle members today).
- ⌘K is already the universal search (it finds circles): rank circle hits higher; do not add a
  second ⌘K. Escape already re-locks hidden chats: one Escape order (close overlay → exit Focus),
  never both.
- The mac app does not notify for the chat on screen: the chat side panel inside a circle must
  still report the open chat.

## Plan
| # | Step | Size |
|---|---|---|
| 0 | In flight: activity suggestions, add suggestion to a circle, merge circles, merge a sub-circle into its parent | — |
| 1 | Data model: shared vs fully-in people (computed from group overlap), DM circle membership computed, task→circle rule with the AI classifier (confidence bar, unclassified otherwise), backfill classifier over open tasks, cleanup tool (dry run) for auto-added contacts and copied tasks | L |
| 2 | Circle API for the home page: needs-you, tasks by kind (same rule and count as the Tasks page), meetings (upcoming / recent / no time), chats (active / quiet), people (fully vs shared), sub-circles with counts, digest age | M |
| 3 | URL routes for circles (research first: hash route vs a router package), Back/Forward, remove the hidden "resume Focus" storage | M |
| 4 | One shared circle tree with search and recent circles; replaces the switcher, 3 tree builders, 4 flat lists, 2 pickers | M |
| 5 | Circle home page inside the normal layout (header + breadcrumb + Focus switch, Needs you, Tasks, Meetings, Chats, People, sub-circle cards; side panel for chat/task/meeting) + Settings and People tabs; remove FocusMode, FocusSwitcher, AdminSlideOver, CirclePopover | L |
| 6 | Circle chip in the chat header as a link; task and meeting circle chips as links; circle filter in Meetings and the chat list | M |
| 7 | Phone layout; stale circle care (digest age, "no activity in 30 days" → archive) | M |
| 8 | Visual check on real data (screenshots desktop/phone, dark/light, RTL), then merge | S |
| Later | Focus as a global scope filter across Chats/Tasks/Meetings/notifications (all 3 notification paths); tree drag moves instead of copies | L |

## Routing decision (research 2026-11-28)
Own hash router (~40 lines, `web/src/router/hash.ts`, `useSyncExternalStore` on `hashchange`),
not a package. Checked: wouter 3.13.0 (2.7 KB, 2.6M/week), react-router-dom 7.18.7 (62.6 KB),
@tanstack/react-router 1.170.46 (31 KB). Hash URLs never reach the Go server (no clash with root
API paths like `/contacts/...`) and work in the macOS WKWebView (`webView.reload()` keeps the
hash). Phase 1: `#/circles`, `#/circles/<id>`, `#/circles/<id>/<tab>`. Later: chats, tasks,
meetings. Hidden or only-unlocked-for-now chats never go into the URL; the Esc relock replaces
the hash. Push a history entry only on a user action. Design reference:
`circles-home-mockup.html` (scratchpad, copied next to this file).
