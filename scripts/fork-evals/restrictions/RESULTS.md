# Intake and MCP limits eval results

Synthetic four-document vault. Before is the binary built at `59513c08`, which joins both limits in one `[substrate]` table; after splits them into `[intake] api_only` and `[mcp] tools`. The old table can express only the default and both modes, so intake-only and tools-only report `supported = 0` before. The default and both modes are identical before and after: no sample in either changed. Regenerate with the commands in the eval's package comment.

### both

| Measure | Before | After | Delta |
| --- | --- | --- | --- |
| intake_accepted | 1 | 1 | 0 |
| intake_refused | 16 | 16 | 0 |
| mcp_tools | 3 | 3 | 0 |
| supported | 1 | 1 | 0 |

### default

| Measure | Before | After | Delta |
| --- | --- | --- | --- |
| intake_accepted | 7 | 7 | 0 |
| mcp_tools | 52 | 52 | 0 |
| supported | 1 | 1 | 0 |

### intake

| Measure | Before | After | Delta |
| --- | --- | --- | --- |
| intake_accepted | 0 | 1 | +1 |
| intake_refused | 0 | 16 | +16 |
| mcp_tools | 0 | 52 | +52 |
| supported | 0 | 1 | +1 |

### tools

| Measure | Before | After | Delta |
| --- | --- | --- | --- |
| intake_accepted | 0 | 7 | +7 |
| mcp_tools | 0 | 3 | +3 |
| supported | 0 | 1 | +1 |

The after run of the `intake` mode refuses the same 16 probes and accepts only the plain upload as `both` does, while keeping all 52 tools. The `tools` mode lists the 3 allowlisted tools and accepts every intake probe the default does.

## Daemon status connections

`TestStatusConnections` counts the connections `docbank daemon status --json` opens. Status still reads two endpoints on one proven connection; only the second endpoint's name and fields changed.

### daemon status

| Measure | Before | After | Delta |
| --- | --- | --- | --- |
| proven_connections_for_reads | 1 | 1 | 0 |
| status_reads | 2 | 2 | 0 |
