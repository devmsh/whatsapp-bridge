# Circles and Focus mode: review and decision

Date: 2026-11-28. Branch reviewed: `main` (read-only). Sources: 6 reports (code-focus, code-circles, click-paths, data, direction, design).

Screenshots:
- Click paths: `/private/tmp/claude-501/-Users-devmsh-projects-whatsapp-bridge/b8ea1e0a-4f0b-43af-9109-7cbf013d0bd1/scratchpad/circles-review/shots/`
- Design audit: `/private/tmp/claude-501/-Users-devmsh-projects-whatsapp-bridge/b8ea1e0a-4f0b-43af-9109-7cbf013d0bd1/scratchpad/circles-review/design/`

## Short answer

- **Keep the idea of circles.** The user lives in about 9 circles every day (Agentic Transformation, MoFA, Balance, ZOD, Sentra, Midad, ID8, OneStudio, xSpace).
- **Rebuild Focus mode.** It is a separate full-screen "app inside the app". That is the root of the enter, exit and switch pain.
- **New model:** a circle is a normal page inside the app (like the Tasks page), with its own URL. "Focus" becomes a switch on that page, not a separate world.
- **Fix the data first.** Today a circle shows the wrong tasks: Focus hides 69 of 72 open tasks, and one contact copies 22 tasks into 16 circles. A nicer screen on top of wrong data will still feel broken.

---

## 1. Verdict per place

### The idea of circles: KEEP, but change its job

- Old job: "where AI extraction runs". That ended on 2026-11-27 (task themes decision 5, `e81ef84`: extraction now reads every allowed chat).
- New job: **a lens** (a saved view and filter) over chats, tasks, meetings and people for one part of the business.
- Evidence it is worth keeping: 24 circles, 418 member chats, 271 meeting-to-circle links in 20 circles, 22 digests.
- Evidence it needs cleaning: 3 circles have 0 messages in 30 days (TaxFlow, ثمانون, Unclassified Leads); 2 have almost none (Communities 7, CVB 18); 59 of 115 active chats (2,666 messages) are in no circle.

### Places

| Place | Verdict | Evidence |
|---|---|---|
| Focus mode as a full-screen takeover (`FocusMode.tsx`, `Explorer.tsx:835-886`) | **Rebuild** as the circle home page | Early return hides rail, chat list, Tasks, Meetings. No URL (Back left the app). 7 clicks for enter → switch → back to chats (`05-biv-focus.png`, `10-after-exit-focus.png`). Header 1226px wide at 420px, Exit button not reachable on phone (`design/17-focus-420-light.png`). Grid needs 600px+ (`FocusMode.tsx:209`). |
| `openCircle` entry (`Explorer.tsx:779-786`) | **Revamp** | Sets `focusManagingIntent=true`, so all 7 entry points land with Manage covering about 47% of the screen. No click lands on the dashboard. |
| Exits from Focus (`Explorer.tsx:857-875`) | **Revamp** | Opening a task, a chat's tasks, or a chat from Manage calls `setFocusCircleId(null)`. No way back. Extract modal close also exits (`CircleView.tsx:610-612`). No Escape exit. |
| Rail "Focus" item (`Rail.tsx:25`, `:98`, `Explorer.tsx:908-913`) | **Remove** (dead code) | Not in the rail list (`Rail.tsx:237-241`). The "resume last circle" branch can never run. |
| Reload into Focus (`wa.focus-circle-id`, `Explorer.tsx:77-86`, `:649-656`) | **Remove** (replace with URL) | App reopens inside a circle the user did not choose (`shots/18-reload-lands-in-focus.png`). |
| FocusSwitcher (`FocusSwitcher.tsx`, 95 lines) | **Remove** (replace with tree + search) | Flat A-Z list of 24, about 8 rows visible (`max-h-80`), MoFA is row 12, no tree, no search, no counts, no Escape (`:63-87`). Dead null label (`:41-43`). |
| ↑ parent / ↳ child header chips (`FocusMode.tsx:145-176`) | **Remove** (replace with breadcrumb + sub-circle list) | OneStudio shows 11 chips in one row. ZOD shows only "↑ BIV", not the full path. MoFA is 4 levels deep. |
| FocusStream (`FocusStream.tsx`) | **Enhance and move** into the circle home as the "Needs you" section | Good idea: one ranked list (overdue 3 > awaiting reply 2.5 > due today 2 > mention 1 > moving 0.5). Broken: shows only `accepted` tasks (`:178`), so 69 of 72 open tasks are hidden. Chat tasks show only if overdue or due today (`:203`); 67 of 72 have `due_at=0`. Ignores `kind` and `maybe_done`; Done calls `updateTask` directly (`:285`). Chat list loads once, no `.catch` (`:88-97`, `:91`). Bare `setTimeout` poll (`:99-151`), not `usePoll`. |
| FocusTasks (`FocusTasks.tsx`) | **Merge** into the circle home tasks section (reuse `TasksView`) | Every task click exits Focus (`:43`, `:46`). `counts={null}`, `version={0}` (`:34-41`), so detail never refreshes. Shows "No open tasks" instead of loading (`shots/20-focus-see-all-tasks.png`). |
| CircleView as "Manage" slide-over (`CircleView.tsx`, 854 lines, `AdminSlideOver.tsx:63`) | **Revamp** into a "Settings" and "People" tab of the circle home | Toolbar of 8 buttons, 2 emoji-only. Name cut to "O..". "N members" counts sub-circles and auto-added contacts (`:256`). No meetings, no tasks, no breadcrumb. ProfileCard shows twice with the popover (`:333`). Slide animation is dead (`AdminSlideOver.tsx:47-48`). |
| CircleSettings modal (`CircleSettings.tsx`) | **Merge** into the Settings tab | Name and colour repeat the header (`CircleView.tsx:142-167`). Stays open after Save (`:40-49`). |
| CirclePopover + FocusProfile | **Merge** into the home "About" header and "People" tab | Flat list you cannot click; OneStudio has 169 rows. `memberLabel` copied (`CircleView.tsx:101`). Comment says "Escape-adjacent" close, but there is none (`CirclePopover.tsx:7`). |
| Circles page tree (`CirclesPanel.tsx`) | **Enhance** and make it the circle navigator | Good: tree, counts, Recommendations, Unassigned. Bad: never highlights a row (`selected={null}`, `Explorer.tsx:1256`); main pane shows "Your messages" (`:1661`); drag copies instead of moves (`:58-67`); cannot un-nest; every row reads "Drag onto another circle to nest it" (`:108-111`, `:135`); BIV is row 20 of 24, below the fold. |
| Chat circle chip (`ChatCircles.tsx`, in ⋮ menu footer `MessageThread.tsx:1194`) | **Revamp** | Hidden under 11 menu items. Shows "1 circle ▾", not the name. Rows are add/remove switches, not links (`:91-110`); one wrong click removes a chat. Cannot open the circle. |
| CirclePickerModal (ChatList context menu, `ChatList.tsx:1051`) | **Merge** with ChatCircles (one picker) | Second add/remove UI. `buildCircleTree` (`ChatList.tsx:908`) uses first parent only; a loop makes circles vanish. |
| Chat list (`ChatList.tsx:250-258`) | **Enhance** | No circle filter (pills: All, Unread, Groups, Meetings, Intros). No circle dots on rows (`shots/01-chats-home.png`). |
| Recommendations (`RecommendationsView.tsx`) | **Enhance** (in-flight work covers part) | Chip text about 1.3:1 contrast in light theme (`:208`). Adds members one call at a time, errors ignored (`:139-141`). Names like "To"; names change between loads (`design/21-recommendations-1440-dark.png`). |
| Unassigned (`UnassignedView.tsx`) | **Keep**, small fixes | Works and stays computed (`8cfb040`). Bulk add stops at first error and leaves half done (`:205-218`). The 900-message "Agentic Transformation" group is listed here although a circle with that name exists (`design/13-unassigned-1440-light.png`). |
| Tasks sidebar circle filter (`TasksSidebar.tsx`) | **Enhance** | Flat, sorted by count, only circles with >0 tasks (`:69-72`, `:88-98`). No tree, no "open circle" link. 9 to 11 circles show exactly 22 tasks (`shots/15-tasks-biv-filter.png`). |
| Task detail circle badges (`TaskView.tsx:317-330`) | **Enhance** | Badges are not links; only an "×" that removes. One Alaa task shows 17 badges (`shots/16-task-detail.png`). |
| Meetings (`MeetingsView.tsx`) | **Enhance** | Circle dots on rows (`:177`), chips in detail (`:670`). No circle filter (`:788`). Chip click opens Focus + Manage (`:678`). Focus shows 0 meetings; `onOpenMeeting` not passed in Focus (`FocusMode.tsx:264-286`, `MessageThread.tsx:1378`). |
| Circle digest / briefing (`handler_circle_digest.go`) | **Keep** backend, **enhance** display | 22 digests for 24 circles. Only 8 are from the last 2 days; 10 are from Sep 4-11; Sopify Jul 1; RevXAI and Sumud have none. Every switch to a circle with 10+ new messages starts an AI digest (`:56-75`). Show the age and a refresh button. |
| Sub-circles (member_type `circle`) | **Enhance** | 17 child links, 7 top-level. Shown 4 different ways. Rolled up in Focus/digest/export (`FlattenCircleChats`, `circles.go:581`; OneStudio = 328 chats) but not in the Tasks filter (`tasks.go:428`, `taskUtil.ts:81`). |
| Group add → contacts auto-add (`handler_circles.go:398`, `circles.go:321`) | **Revamp** (needs a decision) | 414 contact links vs 132 group links. OneStudio 109 contacts, ID8 62, Communities 51. Removing a group leaves its contacts. |
| Task circle inheritance (`internal/extract/persist.go:214-222`, `:82`) | **Revamp** (needs a decision) | A task gets every circle of its owner contact. Alaa is in 17 circles, so 22 tasks sit in 16 circles each. Most are not related to those circles. |

---

## 2. User problems, in plain words (ranked)

1. **Getting in, out and around is hard.**
   - No click opens a circle directly. Every entry opens Focus with the Manage panel on top. 1 extra click to close it.
   - The only real exit is the "Exit Focus" button. It lands on the Circles list, not where you came from.
   - Moving BIV → ZOD → OneStudio → MoFA takes 5 clicks plus a scroll.
   - Browser Back leaves the app. Reload throws you back into Focus.
   - On a phone you cannot exit at all.
2. **You lose your place.**
   - Opening a task or a chat's tasks from Focus throws you out of Focus with no warning.
   - Entering Focus closes the chat you had open. Exiting does not bring it back.
   - Switching circle clears the open chat and reply drafts.
3. **The tasks in a circle are wrong.**
   - Focus shows only 3 of 72 open tasks (accepted filter, but the review step was removed on 2026-11-28).
   - One person (Alaa, in 17 circles) puts the same 22 tasks into 16 circles.
   - Focus, the Tasks page and "See all tasks" give 3 different counts for BIV (2, 22, 0).
   - 20 open tasks have no circle and never appear under any circle.
4. **Meetings are not part of a circle.** Focus shows 0 of 271 meeting links. The Meetings page cannot filter by circle. 107 of 297 meetings (36%) have no circle, and you cannot set one by hand.
5. **Too many places for one job.**
   - 3 different tree builders (`CirclesPanel.tsx:87-90`, `circleTree.ts:30`, `ChatList.tsx:908`) and 4 flat lists (FocusSwitcher, ChatCircles, AddMembers tab `CircleView.tsx:739`, TasksSidebar).
   - 2 add/remove-chat pickers (ChatCircles, CirclePickerModal).
   - Circle info in 3 places (popover, Manage, Settings modal).
   - Sub-circle creation written twice (`CirclesPanel.tsx:69`, `CircleView.tsx:126`).
6. **A chat does not tell you its circle.** The circle is hidden at the bottom of the ⋮ menu. A task badge is not a link. You cannot jump from a chat or a task to its circle.
7. **Circles go stale and noisy.**
   - Old summaries (10 from September) are shown with no age warning.
   - Empty circles (TaxFlow, ثمانون) look busy because of copied tasks.
   - Auto-added contacts pull 1-to-1 chats into big circles.
   - The busiest group (900 messages) sits outside its own circle.
   - Only 2 of 24 circles have keywords.
8. **Small UI faults.** Low contrast chips, wrong screen-reader names, drag that copies, 11 chips in a row, dead slide animation.

---

## 3. Recommended direction

Base: **designer direction A** (a circle is a page inside the normal app). Graft: **B's scope switch** as the new meaning of "Focus", and **C's quick repairs** as the first step so the user feels relief this week.

### Navigation model

- **Rail → Circles** opens a 2-column layout, the same pattern as the Tasks page:
  - Second column: the circle tree with a search box at the top, counts per row (needs you / open tasks / next meeting), Recommendations and Unassigned at the bottom.
  - Main area: the circle home.
- **The rail never disappears.** Chats, Tasks and Meetings are always one click away.
- **Every circle has a URL**, for example `#/circles/12`. Back and Forward work. Reload opens the same page, by choice of the URL, not by hidden browser storage.
  - Research first: the app has no router today. Check if a small hash route is enough, or verify a router package on npm before adding one (CLAUDE.md research-first rule).
- **One circle picker everywhere:** one shared tree component (from `circleTree.ts`, loop-safe) with search and Escape. It replaces the switcher, the 3 tree builders and the 4 flat lists.
- **Quick jump:** a keyboard key (for example ⌘K "go to circle") and "recent circles" at the top of the tree.
- **Links in, everywhere:** circle chips in the chat header, task detail, and meetings all open the circle home (one click). Changing membership is a separate small "Edit circles" action, not the chip itself.

### What the circle home shows (top to bottom)

1. **Header:** breadcrumb (OneStudio › ID8 › Sentra › MoFA), colour, name, purpose (one line), briefing age + refresh, a "Focus" switch, and a "⋯" menu (Settings, Export, Extract, Delete).
2. **Needs you:** the FocusStream ranking, fixed: all open tasks (not only accepted), task kinds (On me / Asked by me / Team), Maybe done with its proof, awaiting reply, mentions.
3. **Tasks:** reuse `TasksView` / `TaskRow`, filtered to this circle, split by kind. Same rule and same count as the Tasks page.
4. **Meetings:** upcoming (next 14 days), recent (last 30 days), and "no time" in a folded list. Click opens the meeting.
5. **Chats:** active chats first, quiet chats folded.
6. **People and sub-circles:** a clickable people list; sub-circles as cards with their own counts.
7. **Tabs or sections for Settings:** name, colour, keywords, notes, members (the useful parts of CircleView and CircleSettings, in one place).

- **Opening a chat, task or meeting opens a side panel inside the circle.** You never leave the circle. Close the panel and you are where you were.
- **Empty and stale states:** "No activity in 30 days. Archive this circle?" for circles like TaxFlow.

### How Focus relates to the circle

- Focus is **no longer a separate screen**. It is a switch on the circle home: "Focus on this circle".
- When on, a bar at the top of the app says "Focus: MoFA · Exit". Chats, Tasks, Meetings and notifications show only this circle. One click turns it off. Escape also turns it off.
- First version: the switch can just open the circle home. The scope filter across all pages (direction B) comes later, after the user tries the home.

### Sub-circles

- Breadcrumb for the path up. Sub-circle cards for the path down. No more chip rows.
- A parent shows its sub-circles' content **rolled up**, with a clear "include sub-circles" toggle. The same rule is used in the home, the Tasks filter and the counts.
- In the tree: drag **moves** (not copies). Add "Move to top level". Keep the graph loop-safe.

### Rules to keep (from earlier decisions)

- Unassigned stays computed, never stored (`8cfb040`).
- Use `usePoll` for every refresh (battery).
- Hidden, archived and deleted chats stay out of AI and counts.
- Task themes and the 3 kinds stay.
- Digest backend stays. Do not start real extraction or profile runs while testing.

---

## 4. Plan

### Already being built (separate in-flight work, do not repeat)

- Activity-based circle suggestions.
- Add a recommendation to an existing circle.
- Merge two circles.
- Merge a sub-circle into its parent.

The plan below must not edit the same code at the same time. Steps 9 and 10 touch Recommendations and the tree; do them after that work merges.

### Steps

| # | Step | Size | Places changed |
|---|---|---|---|
| **Quick fixes (this week, inside today's Focus)** | | | |
| 1 | Show all open tasks in FocusStream: drop the `accepted` filter (`FocusStream.tsx:178`); count `pending_review` as open, like `taskUtil.ts:78-80` | S | FocusStream |
| 2 | Circle click opens the dashboard, not Manage (`openCircle`, `Explorer.tsx:779-786`) | S | Explorer, all 7 entry points |
| 3 | Stop the accidental exits: open task / chat tasks / chat in Focus's right pane (`Explorer.tsx:857-875`, `FocusTasks.tsx:43-46`, `CircleView.tsx:610-612`) | S | Explorer, FocusTasks, CircleView |
| 4 | Escape: close switcher, popover, slide-over, then exit Focus. Exit returns to the place you came from (tab + open chat) | S | FocusMode, FocusSwitcher, CirclePopover, AdminSlideOver |
| 5 | Pass `onOpenMeeting` into the Focus thread so the MeetingBar shows (`FocusMode.tsx:264-286`) | S | FocusMode |
| 6 | Small bugs: `.catch` and refresh of circle chats (`FocusStream.tsx:88-97`); digest poll via `usePoll`; FocusTasks loading state and `version`; remove dead rail Focus code; contrast (`RecommendationsView.tsx:208`); row a11y name (`CirclesPanel.tsx:135`); highlight the selected row | S | FocusStream, FocusTasks, Rail, Explorer, Recommendations, CirclesPanel |
| 7 | Circle name chip in the chat header, as a link; task badges as links (`TaskView.tsx:317-330`) | S | MessageThread, ChatCircles, TaskView |
| **Data fixes (after decision D1 and D4)** | | | |
| 8 | Task-to-circle rule: change `inheritedCircles` (`persist.go:214-222`) and one shared rule for Focus, Tasks filter and counts (incl. sub-circle roll-up). Offer a one-time cleanup of the 22 copied tasks (dry run first, user approves) | M | extract/persist.go, tasks.go, taskUtil.ts, FocusStream |
| 9 | Group add stops auto-adding all its contacts (or makes it a choice). Offer cleanup of the 414 contact links (dry run first) | M | handler_circles.go, circles.go, CircleView add flow |
| **Circle home (the rebuild)** | | | |
| 10 | URL routes for circles (`#/circles/:id`), Back/Forward, remove `wa.focus-circle-id` resume | M | Explorer |
| 11 | One shared circle tree + search + recent + ⌘K jump; replace switcher, 3 tree builders, 4 flat lists, 2 pickers | M | CirclesPanel, circleTree.ts, ChatList, ChatCircles, CirclePickerModal, TasksSidebar, CircleView AddMembers, FocusSwitcher (removed) |
| 12 | Circle home page inside the normal layout: header + breadcrumb, Needs you, Tasks (reuse TasksView), Meetings, Chats, People, sub-circle cards; side panel for chat/task/meeting | L | new CircleHome, FocusStream (moved), FocusTasks (merged), FocusMode (removed), Explorer |
| 13 | Settings and People tabs from CircleView + CircleSettings + FocusProfile; remove AdminSlideOver and the popover | M | CircleView, CircleSettings, FocusProfile, CirclePopover, AdminSlideOver |
| 14 | Phone layout for the circle home (one column, panel as full screen with Back) | M | CircleHome |
| 15 | Circle filter in Meetings and in the chat list; circle dots on chat rows | M | MeetingsView, ChatList |
| 16 | Stale circle care: digest age + refresh; "no activity in 30 days" banner with Archive | S | CircleHome, digest display |
| **Later** | | | |
| 17 | Focus as a global scope switch across Chats, Tasks, Meetings, notifications (direction B) | L | every list, notification paths (Swift, web hook, Go SSE: check all 3) |
| 18 | Tree drag moves (not copies), "Move to top level" | S | CirclesPanel, circles API |

### Neighbour places that must change with the circle work

- Tasks page: same circle rule and counts; tree filter; link to the circle home.
- Meetings: circle filter; chips open the circle home.
- Chat thread and chat list: circle chip in the header, circle filter.
- Notifications: if Focus becomes a scope (step 17), all 3 notification paths.
- macOS app shell: rebuild and relaunch after UI changes.

### Out of scope

- The digest backend and AI profile logic.
- Task themes and extraction logic (except the circle tagging rule in step 8).
- Meeting circle voting and "let the model pick a meeting's circle" (backlog).
- Pin a meeting to a circle by hand (backlog), unless the user wants it in step 15.
- Filling circle keywords (backlog, 2 of 24 have them).
- The 4 in-flight items listed above.
- The Go N+1 task query (`tasks.go:184-185`) and the double parent/child read (`handler_circles.go:142`): note for performance work, not this revamp.

If the user chooses not to do steps 17 or 18 now, add them to `docs/backlog.md`.

---

## 5. Open decisions (only the user can make these)

### D1. Which tasks belong to a circle?

- Today: a task gets every circle of its owner person. That is why 22 tasks sit in 16 circles.
- Options:
  - **A. Only from the chat.** The task belongs to the circle(s) of the chat it came from. Plus a manual pin. *(Recommended: clear and matches what the user expects.)*
  - B. From the chat and from people (today's rule), but only when the person is in 1 or 2 circles.
  - C. Keep today's rule.

### D2. What is Focus mode from now on?

- Options:
  - **A. No more separate screen.** A circle is a normal page with a URL. "Focus" is a switch on it; later it filters the whole app to that circle. *(Recommended: fixes enter, exit and switch by design, and matches the Tasks page the user likes.)*
  - B. Keep the full-screen Focus, but repair it (rail inside, searchable tree, no accidental exits, phone layout). Cheapest, but two "apps" stay.
  - C. Only a global "Working in: X" filter at the top of the rail, no circle home page.

### D3. Does a parent circle show its sub-circles' content?

- Example: OneStudio holds 11 sub-circles; rolled up it has 328 chats.
- Options:
  - **A. Yes by default, with an "include sub-circles" toggle.** Same rule in every place. *(Recommended.)*
  - B. No. A parent shows only its direct members. Sub-circles appear as cards.

### D4. When you add a group to a circle, should all its people be added too?

- Today: yes. Result: 414 contact links, and their 1-to-1 chats flow into the circle.
- Options:
  - **A. No. Add only the group. Offer a one-time cleanup of the auto-added people (you approve the list).** *(Recommended: cuts noise in big circles like OneStudio, ID8, Communities.)*
  - B. Ask each time ("also add 12 people?").
  - C. Keep today's behaviour.
