# Local-text consent across fingerprint changes

Consent binds to the exact processing-profile fingerprint. The built-in
`local-text` profile's fingerprint moves when its rendition identity moves:

- Releases before the routing reader (PR #14) used the plaintext-only identity.
- The routing reader declares the composite `localtext.in-process-v1`
  identity, without Office formats.
- A vault that sets `[office_pdf]` adds the Office formats, which changes the
  identity again, and so does removing the section.

An upgrade or an `[office_pdf]` toggle therefore left the earlier grant on a
fingerprint the daemon no longer runs. Three vault shapes lost semantic search
without notice: a saved `--embedding-server` target, a vault with revocation
history, and a vault that toggled `[office_pdf]`.

## Rule

The daemon carries an operator's approval across these identities. It never
creates an approval nobody gave.

- `config.Config.WithLocalTextRendition` rebuilds the recipe under one earlier
  `config.LocalTextIdentity`. `earlierLocalTextConfigs` lists every identity the
  recipe has carried (plaintext-only, routing, routing with Office) for the
  built-in models, or for the saved target.
- At startup the daemon builds one `processing.Service` per distinct earlier
  fingerprint and sets them as `LocalTextSetup.Previous`.
- `LocalTextSetup.CarryConsent` copies an earlier identity's grants to the
  current profile only when the current profile holds none and an earlier
  identity has every operation active. It uses `GrantInheritedConsentSet`, so
  the copy keeps the source expiry and fails if the target has any decision.
- `InitializeInherited` takes the same path for the inherited built-in lane.
  An earlier identity that is expired, revoked or partly granted blocks a fresh
  grant, as an earlier revocation did before.

A vault revoked and never re-approved stays withdrawn.

## Replay and warnings

- `ClaimRenditionJob` replays an interrupted `localtext.in-process-v1` job as it
  does a local PDF or worker job. Every reader runs on this host, so a repeated
  call has no external side effect. The crash-recovery contract test covers
  SQLite and PostgreSQL.
- A search result carries only the warnings of builds its evidence cites, as the
  deduplicated, sorted union. A name match, or a result whose cited build was
  purged, carries none. Search annotates results after cutting to the limit.

## Eval

`scripts/fork-evals/local-text-upgrade` creates vaults with the pre-routing
daemon, upgrades them and measures consent, semantic search, later imports,
interrupted jobs and name-hit warnings. `RESULTS.md` there holds the delta.
