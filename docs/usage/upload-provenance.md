---
last_edited: 2026-12-16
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
| `source_kind` | yes | The kind of source, such as `example.receipt/v1`. |
| `source_description` | yes | Your identifier for this origin, such as a receipt ID. |
| `original_path` | yes | Where the document came from. Docbank stores it and never opens it. |
| `supersedes` | no | The identity of an earlier fact on the same node that this fact replaces. |

```bash
curl -sS -X POST \
  "http://127.0.0.1:7777/api/v1/uploads?parent_path=/inbox&name=report.txt" \
  -H "X-Api-Key: $DOCBANK_API_KEY" \
  -H "X-Docbank-Blob-Hash: $(sha256sum report.txt | cut -d' ' -f1)" \
  -H "X-Docbank-Blob-Size: $(wc -c < report.txt)" \
  -H 'X-Docbank-Provenance: {"source_kind":"example.receipt/v1","source_description":"rcpt-0001","original_path":"origin://example/reports/report.txt"}' \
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
  "http://127.0.0.1:7777/api/v1/provenance/versions?source_kind=example.receipt/v1&source_description=rcpt-0001"
```

Only an origin sent with an upload or a content replacement is tied to a version.
`POST /nodes/{id}/provenance` adds a fact to the node and never to a version, so
the lookup does not return it. Bytes that two origins sent produce one version
with two facts, so each receipt returns that version.

## Map your own receipt

| Your receipt value | Provenance field |
| --- | --- |
| The schema ID, such as `example.receipt/v1` | `source_kind` |
| The receipt ID, such as `rcpt-0001` | `source_description` |
| The origin locator, such as `origin://example/reports/report.txt` | `original_path` |
| The identity of the earlier fact this one replaces | `supersedes` |

Docbank keeps the receipt ID as an opaque string. It does not read the receipt.

## Publish a new revision

`supersedes` must name an active fact on the same node. Docbank refuses a fact
that names a missing fact, a fact on another node, or a fact that a later fact
already replaced, with `409` and the code `provenance_mismatch`. A fact that
Docbank recorded for its own ingest cannot be replaced.

To publish a new revision of a document you already sent:

1. Call `GET /api/v1/provenance/versions` with the old receipt. The item holds
   `node_id` and `provenance_identity`. It does not hold the node revision.
2. Call `GET /api/v1/nodes/{id}` for that `node_id`. The response body has the
   current `revision`, and the `ETag` header holds the same value, quoted.
3. Call `PUT /api/v1/nodes/{id}/content` with the new bytes, an `If-Match`
   header holding that revision or `ETag`, and an `X-Docbank-Provenance` header
   whose `supersedes` is the `provenance_identity` from step 1.

The old receipt then still returns the old version, now with `active` set to
`false`. The new receipt returns the new version with `active` set to `true`.

## Retries and refused requests

- A retry is a no-op only for `POST /api/v1/uploads`, and only when the fact is
  identical (same origin, same `supersedes`) and the node's current version is
  the version it is bound to. A different fact on the same version is added as
  a new fact.
- Do not blindly retry a `PUT /api/v1/nodes/{id}/content` whose outcome you
  do not know, for example after a timeout. If the first write committed,
  retrying with its original revision returns `412`. Retrying with a fresh
  revision can write another version, or return `409` when the `supersedes`
  fact is already replaced. First reconcile: look up the new receipt with
  `GET /api/v1/provenance/versions`. If it returns a version, the write
  committed and you are done. If it returns nothing, read the node again, take
  its current revision, and send the write once more.
- In [substrate mode](../configuration.md), a `POST /api/v1/uploads` request
  that carries `X-Docbank-URL-Fetch` is refused with `403` before the upload is
  validated. Uploads without that header work normally.

## Trashed nodes

`GET /api/v1/provenance/versions` does not look at trash. A version on a trashed
node is still returned, with `active` unchanged. The item carries no trash
state, so read the node when you need to know whether it is trashed.
