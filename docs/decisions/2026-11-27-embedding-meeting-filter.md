# Decision: an embedding filter for finding meetings

Date: 2026-11-27. Status: decided, being built.

## The problem

The meeting finder only reads a chat when a keyword rule (`extract.MentionsMeetingTalk`)
flags new messages. A test on our own data showed that this rule misses many meetings.

## What we measured

Data: 34,183 messages in the 59 chats that have meetings. A message counts as
"meeting" when a meeting was found from it (279 messages). These labels come from
the model, not from a person, and the finder only ever read keyword-flagged chats,
so the keyword rule looks better here than it really is.

Model `intfloat/multilingual-e5-small`, one vector per message, a logistic
regression trained on other chats (5 folds by chat):

| Filter | Messages sent on | Meetings caught |
|---|---|---|
| Keyword rule (today) | 7.9% | 60% |
| Keyword + top 2% by embedding | 9.9% | 68% |
| Keyword + top 5% by embedding | 12.9% | 76% |
| Keyword + top 10% by embedding | 17.9% | 91% |

Also measured:
- Embeddings alone, at the keyword's budget, are no better than keywords (57% vs 60%).
  The value is in catching what the keyword rule misses.
- `BAAI/bge-m3` (5x bigger, 10x slower) was not better than e5-small.
- Adding the two previous messages to each message made results worse.
- Tasks: only 33 hand-labelled task messages exist. AUC 0.73, too weak to use.
  Re-test when about 200 tasks have been reviewed.

## Options for running the model

| | A: in the Go bridge (hugot, pure Go backend) | B: a Node helper (transformers.js) |
|---|---|---|
| Good | One program, no cgo library, no extra process | Most-used library |
| Bad | Needs Go 1.27 and GOEXPERIMENT=simd for speed | One more long-running process |

Measured on this Mac (M-series), 256 messages:
- hugot v0.9.0, pure Go backend: 40 ms per message; with GOEXPERIMENT=simd: 3 ms.
- Vectors match the Python run: mean cosine 0.987, lowest 0.91.

Evidence for the libraries (checked 2026-11-27): `knights-analytics/hugot` 668 stars,
release v0.9.0 on 2026-11-24; model `intfloat/multilingual-e5-small` 9.5M downloads a
month (ONNX copy: `Xenova/multilingual-e5-small`, 470 MB fp32).

## Decision

Build A. Keyword OR embedding score in the top 10%. The model sits behind a small
port (`internal/embed`), so it can be swapped in one file.

No vector database is needed: the classifier scores each message on its own.
Vectors are stored as BLOBs in SQLite for retraining.

## What is not decided

- Tasks: wait for real review labels.
- Retrieval (finding messages similar to an open meeting): possible later with the
  same vectors.
