---
last_edited: 2026-12-15
title: Record where an upload came from
description: Send an origin fact with an upload, bind it to the exact content version, and find versions by receipt ID.
---

# Record where an upload came from

An application that publishes documents into Docbank often holds a receipt for
each one. A receipt says where the document came from and when it was collected.
Send that origin with the upload. Docbank stores the version and the origin in
one step, and ties the origin to that exact version.

Use this when you want to find a version again from your own receipt ID, for
example after you rebuild your own index. It works with
[API-only intake](../configuration.md#api-only-intake), because the request carries no fetched URL.

## Send an origin with an upload

Add the `X-Docbank-Provenance` header to `POST /api/v1/uploads` or to
`PUT /api/v1/nodes/{id}/content`. Its value is one JSON object:

| Field | Required | Meaning |
| --- | --- | --- |
| `source_kind` | yes | The kind of source, such as `collector.receipt/v1`. |
| `source_description` | yes | Your identifier for this origin, such as a receipt ID. |
| `original_path` | yes | Where the document came from. Docbank stores it and never opens it. |
| `supersedes` | no | The identity of an earlier fact on the same node that this fact replaces. |

```bash
curl -sS -X POST \
  "http://127.0.0.1:7777/api/v1/uploads?parent_path=/inbox&name=report.txt" \
  -H "X-Api-Key: $DOCBANK_API_KEY" \
  -H "X-Docbank-Blob-Hash: $(sha256sum report.txt | cut -d' ' -f1)" \
  -H "X-Docbank-Blob-Size: $(wc -c < report.txt)" \
  -H 'X-Docbank-Provenance: {"source_kind":"collector.receipt/v1","source_description":"rcpt-0001","original_path":"origin://example/reports/report.txt"}' \
  -F "file=@report.txt;type=text/plain"
```

Docbank writes the version, the origin fact and the link between them in one
transaction. If any check fails, none of them is written. The checks include a
digest mismatch, a stale `If-Match` revision, and an invalid fact. A header
that is not valid JSON, or that is sent with `X-Docbank-URL-Fetch`, returns
`422` before any bytes are stored.

An upload of bytes that Docbank already holds under the same name converges on
the existing node. The new fact is bound to that node's current version. A
retry that repeats the same fact adds nothing.

## Read the version a fact belongs to

`GET /api/v1/nodes/{id}/provenance` returns `content_version_id` on each fact
that is bound to a version. Replacing the content keeps the older version's
fact, so each version keeps its own origin. A fact added with
`POST /nodes/{id}/provenance` has no version and omits the field.

## Find versions by receipt

`GET /api/v1/provenance/versions` lists the versions bound to a fact with one
exact `source_kind` and `source_description`. Each item holds the node, the
version, the blob hash, the origin, and whether the fact is still active.

```bash
curl -sS -H "X-Api-Key: $DOCBANK_API_KEY" \
  "http://127.0.0.1:7777/api/v1/provenance/versions?source_kind=collector.receipt/v1&source_description=rcpt-0001"
```

Only an origin sent with an upload or a content replacement is tied to a version.
`POST /nodes/{id}/provenance` adds a fact to the node and never to a version, so
the lookup does not return it. Bytes that two origins sent produce one version
with two facts, so each receipt returns that version.

## Map a `collector.receipt/v1` receipt

| Receipt value | Provenance field |
| --- | --- |
| The schema name `collector.receipt/v1` | `source_kind` |
| The receipt ID, such as `rcpt-0001` | `source_description` |
| The origin locator, such as `origin://example/reports/report.txt` | `original_path` |

Docbank keeps the receipt ID as an opaque string. It does not read the receipt.
