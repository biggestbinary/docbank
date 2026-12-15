# Substrate mode eval results

Synthetic four-document vault. Before is the binary built at `7df2d8e0` (before substrate mode, PR #2); after is `ee45b43b`. A binary without substrate mode rejects the `[substrate]` table, so its substrate run reports `supported = 0`. Default mode is identical before and after: no default-mode sample changed. Regenerate with the commands in the eval's package comment.

Before = before, After = after.

### default

| Measure | Before | After | Delta |
| --- | --- | --- | --- |
| intake_accepted | 7 | 7 | 0 |
| mcp_tools | 52 | 52 | 0 |
| supported | 1 | 1 | 0 |

### substrate

| Measure | Before | After | Delta |
| --- | --- | --- | --- |
| intake_accepted | 0 | 1 | +1 |
| intake_refused | 0 | 16 | +16 |
| mcp_tools | 0 | 3 | +3 |
| supported | 0 | 1 | +1 |

### Changed samples

| Sample | Attribute | Before | After |
| --- | --- | --- | --- |
| substrate/http_search/apples | paths | - | /eval/gamma-list.txt |
| substrate/http_search/marble | paths | - | /eval/alpha-notes.txt,/eval/beta-report.txt |
| substrate/http_search/nonexistentword | paths | - | "" |
| substrate/http_search/quillon | paths | - | /eval/alpha-notes.txt,/eval/gamma-list.txt |
| substrate/http_search/zephyr | paths | - | /eval/alpha-notes.txt,/eval/beta-report.txt |
| substrate/intake/ingest | status | - | refused:intake_disabled |
| substrate/intake/ingest_preflight | status | - | refused:intake_disabled |
| substrate/intake/ingest_stream | status | - | refused:intake_disabled |
| substrate/intake/mailbox_container | status | - | refused:intake_disabled |
| substrate/intake/mailbox_transfer | status | - | refused:intake_disabled |
| substrate/intake/package_container | status | - | refused:intake_disabled |
| substrate/intake/package_import | status | - | refused:intake_disabled |
| substrate/intake/package_preflight | status | - | refused:intake_disabled |
| substrate/intake/photo_checkout | status | - | refused:intake_disabled |
| substrate/intake/photo_import | status | - | refused:intake_disabled |
| substrate/intake/push_sources | status | - | refused:intake_disabled |
| substrate/intake/push_upload | status | - | refused:intake_disabled |
| substrate/intake/upload_plain | status | - | accepted |
| substrate/intake/upload_url_fetch | status | - | refused:intake_disabled |
| substrate/intake/watch_add | status | - | refused:intake_disabled |
| substrate/intake/watch_remove | status | - | refused:intake_disabled |
| substrate/intake/web_upload_socket | status | - | refused:intake_disabled |
| substrate/mcp_search/apples | paths | - | /eval/gamma-list.txt |
| substrate/mcp_search/marble | paths | - | /eval/alpha-notes.txt,/eval/beta-report.txt |
| substrate/mcp_search/nonexistentword | paths | - | "" |
| substrate/mcp_search/quillon | paths | - | /eval/alpha-notes.txt,/eval/gamma-list.txt |
| substrate/mcp_search/zephyr | paths | - | /eval/alpha-notes.txt,/eval/beta-report.txt |
| substrate/mcp_tool/get_document | listed | - | true |
| substrate/mcp_tool/get_vault_info | listed | - | true |
| substrate/mcp_tool/search_documents | listed | - | true |
| substrate/start | error | daemon config invalid | - |

## Daemon status connections

`TestStatusConnections` counts the connections `docbank daemon status --json` opens. Before is `28ad4999`; after is `780f4e63` (one status connection, PR #10). The status output is identical.

Before = before, After = after.

### daemon status

| Measure | Before | After | Delta |
| --- | --- | --- | --- |
| proven_connections_for_reads | 2 | 1 | -1 |
| status_reads | 2 | 2 | 0 |
