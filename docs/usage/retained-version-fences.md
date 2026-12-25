---
title: Read retained versions
description: Read, search and cite an earlier content version of a live file through an explicit source fence.
---

# Read retained versions

A file can have several content versions. Only the newest one is the current
version. Older versions stay in the vault until you prune them. These older
versions are retained versions.

A source fence lists exact content version IDs. When a fence names a retained
version of a live file, Docbank reads that version. It does not move to the
current version. Use this to cite a reviewed version after someone replaces the
file with an unreviewed one.

## What a fence can reach

Each content version ID in a fence must belong to a file that is live. A file is
live when it exists and is not in the trash. A directory is not valid. The ID may
be the current version or a retained version.

These operations accept a retained version:

| Surface | Operation |
| --- | --- |
| HTTP | `POST /api/v1/search` with a `fence`, `GET /api/v1/coverage`, `POST /api/v1/renditions/select`, rendition windows and text reads |
| Go | `ResolveProcessingSourceFence`, fenced `SearchPageWithOptions`, and `ProcessingCoverage` |

`as_of` validity on a fenced HTTP search uses the same rule. It reports on the
version that the fence names.

## What does not change

- MCP tools read current versions only. `get_document`, `search_documents` and
  `answer_question` return an error for a hit on a retained version. Use the HTTP
  routes above to read one.
- Unfenced search (`scope.kind` of `all_live`, or MCP `filters`) reads only the
  current version of each live file.
- A fence rejects a version of a trashed file, a pruned version, and an unknown
  version ID.
- A fence may name only one version of each file. Two versions of the same file
  in one fence are a `validation` error.
- Processing a retained version plans and starts like any other. The plan lists
  no embedding stage and the job starts none, because embeddings serve current
  versions only. The job publishes the rendition for that version.
- Semantic retrieval still reads only current versions. A fence that names a
  retained version returns lexical matches for it, and a semantic or hybrid
  search finds no semantic matches for it, because the vector index holds
  current versions only.
- Embedding coverage of a retained photo version reports the image embedding
  as unavailable, because image embeddings serve current versions only.
- A rendition job queued for a retained version is rejected as stale when the
  file gains another version after the job was queued and the version recorded
  before the job is pruned. Start the job again.
- A text read for a retained version accepts a node revision from the time the
  version was written up to the current node revision. The current version still
  requires the exact current revision.

## Errors

A fence for a trashed file returns `stale_version`. Its message is "content
version is not retained on a live file". A pruned version returns not found.
