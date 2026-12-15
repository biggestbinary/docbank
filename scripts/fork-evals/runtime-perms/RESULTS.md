# Runtime credential permissions eval results

Synthetic scratch vault, real daemon binary, file kinds and modes only. Before is the binary built at `9ed649b2`, the commit before the owner-only runtime record fix (PR #1); after is `ee45b43b`. The before run fails the eval's assertions by design. The embedding-helper case was dropped because it exercises only the kit runtime store. Regenerate with the commands in the eval's package comment.

Before = before, After = after.

### fresh-vault

| Measure | Before | After | Delta |
| --- | --- | --- | --- |
| file_owner_only | 0 | 1 | +1 |
| holds_credential | 1 | 1 | 0 |
| other_user_reads | 0 | 0 | 0 |

### loosened-dir

| Measure | Before | After | Delta |
| --- | --- | --- | --- |
| file_owner_only | 0 | 1 | +1 |
| holds_credential | 1 | 1 | 0 |
| other_user_reads | 1 | 0 | -1 |

### Changed samples

| Sample | Attribute | Before | After |
| --- | --- | --- | --- |
| fresh-vault | file_mode | 0644 | 0600 |
| loosened-dir | file_mode | 0644 | 0600 |
