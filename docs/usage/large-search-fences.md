---
title: Search a large fence
description: Search up to 65,536 exact content versions in one request, and know which operations keep the smaller 4,096-version bound.
---

# Search a large fence

A source fence lists the exact content versions a search may read. One search
request now accepts up to 65,536 distinct versions. Before, a fence above 4,096
versions failed with `422`, so an application that tracks a large reviewed set
had to split it across several searches and merge the results itself. Merged
shard results are not reliable: each shard ranks its own versions, so scores
from different requests are not comparable.

Use a large fence when your application keeps its own list of exact versions,
for example the versions a reviewer approved, and wants one ranked answer over
all of them.

## What accepts a large fence

| Surface | Bound |
| --- | --- |
| `POST /api/v1/search` with a `fence` | 1 to 65,536 versions |
| `docbank search --source-version` | up to 65,536 values |
| Go `DocumentSearchRequest.Fence` | up to `MaxDocumentSearchFenceIDs` |

The fence keeps every rule in [Read retained versions](retained-version-fences.md).
It names at most one version of each file, rejects a trashed file or an unknown
version, and returns nothing outside the list.

## What keeps the 4,096-version bound

These operations return the fence, send it in a URL, or score every pair, so
they stay bounded:

- coverage (`GET /api/v1/coverage`, `get_processing_coverage`);
- similarity (`POST /api/v1/search/similar`, `docbank search --similar-to`);
- fences the daemon resolves for you from `filters`, and explicit lists passed
  to source-fence resolution, including the MCP `search_documents` and
  `answer_question` tools;
- `media_sources` on a search.

A request above the bound fails with `scope_too_large` or `validation` and
names the limit. Search first, then ask for coverage of the versions you need.

## Request size

A 65,536-version fence is about 2.5 MB of JSON. The search route accepts bodies
up to 16 MiB, so the bound comes from the version count, not the body.

## Upgrade

This change raises the daemon protocol revision to 148, so a running older
daemon is replaced the next time a client connects.
