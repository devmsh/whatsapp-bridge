# Reply in my style

Date: 2026-12-14. Source idea: github.com/mrXrobot26/whatsapp-impersonate (MIT).
We port its method, not its connection. That repo drives WhatsApp Desktop on Windows over a
debug port. We already have whatsmeow, so we keep only the parts about writing like the user.

## What we port

1. **Style stats per chat.** From the user's own text messages in one chat: words per message
   (median, 90th percentile), multi-line share, longest lines, emoji share and top emojis, laughs,
   punctuation, frequent words, latest messages, longest messages (their format for long explanations).
   The other side's median words too.
2. **Style checker.** Warnings on a draft, using the stats (port of `send.py warnings()`):
   too long (`n > max(3*median, median+12)`), looks like a list, brackets, 2+ full stops,
   dash or semicolon, tashkeel, formal phrases, hearts to a woman, emoji when the user almost never
   uses emoji here, wrong script (Arabic draft where the user writes Latin here, or the reverse).
   `howto` drafts skip the length, list, bracket and full-stop checks.
3. **Memory.** A global "about me / how I write" text, dated corrections (global or for one chat),
   and facts per chat: gender, nickname, relation, private, auto reply.
4. **Better drafts.** The prompt gets the stats, the notes, the corrections and quote targets.
   It follows the writing rules (short loose lines, one reply per topic, say something real, no
   greeting-card phrases, banter gets banter) and the safety rules. It returns, for each draft,
   the message it answers. After the model, the checker runs. Drafts with warnings get ONE rewrite.
5. **Safety stops (`needs_you`).** The model does not draft, and says why, when the latest
   messages ask for a code, password, money, a transfer, a location or a forward
   (`secret_request`); need a decision or a promise (`decision`); cannot be placed (`unknown`);
   or ask whether the replies are AI (`ai_question`). It gives 2-3 options the user can pick.
6. **Voice, listen first.** Make the voice note with ElevenLabs, cut long pauses, convert to
   OGG/Opus, play it in the app. Send only that exact file when the user presses send.
7. **Auto reply.** Off by default. A global switch plus a switch per chat. Same safety rules.
   Never voice. Leaves anything risky for the user, with options. Every auto send is logged.
8. **MCP tools** so a Claude Code session can draft and check in the user's style.

## Not ported

- The Windows debug-port connection, `restart_whatsapp.ps1`, `cdp.py`, the JS module calls.
- Bulk event replies (Eid, weddings) across many chats: backlog.

## API contract (all JSON, under /api/v2)

### Style for one chat
- `GET  /chats/{jid}/style` → `{ stats: Stats, person: Person, corrections: Correction[] }`
- `PUT  /chats/{jid}/style` body: any of `{gender, nickname, relation, private, auto_reply}` → `{ person: Person }`

```
Stats = { my_count, their_count, median_words, p90_words, their_median_words,
          multiline_pct, max_lines, emoji_pct, top_emojis: [{emoji, count}],
          laugh_pct, punctuation: {".": n, "?": n, ...}, full_stop_rare: bool,
          frequent_words: string[], latest: string[], longest: string[],
          script: "arabic"|"latin"|"mixed"|"", summary: string }   // summary = one short human line
Person = { chat_jid, gender: ""|"male"|"female", nickname, relation, private: bool,
           auto_reply: bool, ai_question_at: int, updated_at: int }
Correction = { id, chat_jid, chat_name, text, created_at }
```

### Drafts
- `POST /chats/{jid}/draft-replies` body (optional): `{ instruction?: string, remember?: bool }`
  `remember` saves `instruction` as a correction for this chat.
  → `{ drafts: Draft[], needs_you: NeedsYou|null, stats_summary: string, newest_ts: int }`

```
Draft = { text, style, reason, quote_msg_id: string, quote_preview: string,
          warnings: [{code, message}] }
NeedsYou = { reason_code: "secret_request"|"decision"|"unknown"|"ai_question",
             reason: string, message_id: string, message_preview: string, options: string[] }
```
- `POST /style/check` body `{ chat_jid, text, howto?: bool }` → `{ warnings: [{code, message}] }`

### Global style settings
- `GET  /style` → `{ about, auto_enabled, tts_ready, corrections: Correction[], auto_chats: [{jid, name}] }`
- `PUT  /style` body: any of `{ about, auto_enabled }` → same shape as GET
- `POST /style/corrections` body `{ chat_jid?: string, text }` → `Correction`
- `DELETE /style/corrections/{id}` → `{ ok: true }`

### Voice preview (listen first)
- `POST /voice-preview` body `{ jid, text }` → `{ id, url, duration_s, heard: string }`
  `url` = `/api/v2/voice-preview/{id}` (GET serves `audio/ogg`). `heard` = local Whisper transcript, or "".
- `POST /voice-preview/{id}/send` body `{ jid, quote_msg_id?: string }` → `{ success, message_id }`
  Sends exactly that stored file (sha256 checked) as a voice note, then deletes it.
- `DELETE /voice-preview/{id}` → `{ ok: true }`

### Auto reply log
- `GET  /auto-replies?unseen=1` → `{ items: AutoReply[], unseen: int }`
- `POST /auto-replies/{id}/seen` → `{ ok: true }`  (id `all` marks every item seen)

```
AutoReply = { id, chat_jid, chat_name, trigger_msg_id, trigger_preview,
              status: "sent"|"left"|"failed", reason, text, options: string[],
              sent_msg_id, created_at, seen: bool }
```

## Decisions

- Auto mode is included now (user decision 2026-12-14). Off by default, global switch plus a switch per chat.
- Voice is listen-first (user decision 2026-12-14). The old `/tts-send` stays for the MCP tool.
- Chats that are not allowed for AI (`notAllowedForAI`) get no drafts and no auto replies.
- Groups get auto replies only when that group's own switch is on.
