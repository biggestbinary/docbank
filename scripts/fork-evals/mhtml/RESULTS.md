# MHTML eval results

Synthetic 42-file corpus. Before drops the extractor (`mhtml_eval_before`); after is `origin/main` at `780f4e63`. Regenerate with the commands in the eval's package comment.

Before = before, After = after.

### .doc

| Measure | Before | After | Delta |
| --- | --- | --- | --- |
| admitted | 8 | 8 | 0 |
| archives | 8 | 8 | 0 |
| detected_mhtml | 8 | 8 | 0 |
| detected_refused:unbounded_media_family | 3 | 3 | 0 |
| expect_warn | 7 | 7 | 0 |
| external_leaked | 0 | 0 | 0 |
| extracted | 0 | 8 | +8 |
| files | 11 | 11 | 0 |
| magic_mime | 8 | 8 | 0 |
| magic_ole2 | 2 | 2 | 0 |
| magic_other | 1 | 1 | 0 |
| refused | 3 | 3 | 0 |
| warned | 0 | 7 | +7 |

### .mht

| Measure | Before | After | Delta |
| --- | --- | --- | --- |
| admitted | 8 | 8 | 0 |
| archives | 8 | 8 | 0 |
| detected_mhtml | 8 | 8 | 0 |
| detected_refused:malformed_input | 3 | 3 | 0 |
| expect_warn | 7 | 7 | 0 |
| external_leaked | 0 | 0 | 0 |
| extracted | 0 | 8 | +8 |
| files | 11 | 11 | 0 |
| magic_mime | 11 | 11 | 0 |
| refused | 3 | 3 | 0 |
| warned | 0 | 7 | +7 |

### .mhtml

| Measure | Before | After | Delta |
| --- | --- | --- | --- |
| admitted | 19 | 19 | 0 |
| archives | 19 | 19 | 0 |
| detected_mhtml | 19 | 19 | 0 |
| detected_refused:malformed_input | 1 | 1 | 0 |
| expect_warn | 14 | 14 | 0 |
| external_leaked | 0 | 0 | 0 |
| extracted | 0 | 19 | +19 |
| files | 20 | 20 | 0 |
| inline_clean | 0 | 1 | +1 |
| inline_only | 1 | 1 | 0 |
| magic_mime | 20 | 20 | 0 |
| refused | 1 | 1 | 0 |
| warned | 0 | 14 | +14 |

### Changed samples

| Sample | Attribute | Before | After |
| --- | --- | --- | --- |
| archive-0.doc | extracted | false | true |
| archive-0.mht | extracted | false | true |
| archive-0.mhtml | extracted | false | true |
| archive-1.mht | extracted | false | true |
| archive-1.mht | warned | false | true |
| archive-1.mhtml | extracted | false | true |
| archive-1.mhtml | warned | false | true |
| archive-2.doc | extracted | false | true |
| archive-2.doc | warned | false | true |
| archive-2.mht | extracted | false | true |
| archive-2.mht | warned | false | true |
| archive-2.mhtml | extracted | false | true |
| archive-2.mhtml | warned | false | true |
| archive-3.mht | extracted | false | true |
| archive-3.mht | warned | false | true |
| archive-3.mhtml | extracted | false | true |
| archive-3.mhtml | warned | false | true |
| archive-4.doc | extracted | false | true |
| archive-4.doc | warned | false | true |
| archive-4.mht | extracted | false | true |
| archive-4.mht | warned | false | true |
| archive-4.mhtml | extracted | false | true |
| archive-4.mhtml | warned | false | true |
| archive-5.mht | extracted | false | true |
| archive-5.mht | warned | false | true |
| archive-5.mhtml | extracted | false | true |
| archive-5.mhtml | warned | false | true |
| archive-6.doc | extracted | false | true |
| archive-6.doc | warned | false | true |
| archive-6.mht | extracted | false | true |
| archive-6.mht | warned | false | true |
| archive-6.mhtml | extracted | false | true |
| archive-6.mhtml | warned | false | true |
| archive-7.doc | extracted | false | true |
| archive-7.doc | warned | false | true |
| archive-7.mht | extracted | false | true |
| archive-7.mht | warned | false | true |
| archive-7.mhtml | extracted | false | true |
| archive-7.mhtml | warned | false | true |
| css-attr-comment.mhtml | extracted | false | true |
| css-cid.mhtml | extracted | false | true |
| css-comment-and-real.mhtml | extracted | false | true |
| css-comment-and-real.mhtml | warned | false | true |
| css-comment-import.mhtml | extracted | false | true |
| css-comment-url.mhtml | extracted | false | true |
| css-escape-hex.mhtml | extracted | false | true |
| css-escape-hex.mhtml | warned | false | true |
| css-escape-url.mhtml | extracted | false | true |
| css-escape-url.mhtml | warned | false | true |
| css-real-attr.mhtml | extracted | false | true |
| css-real-attr.mhtml | warned | false | true |
| css-real-import-url.mhtml | extracted | false | true |
| css-real-import-url.mhtml | warned | false | true |
| css-real-import.mhtml | extracted | false | true |
| css-real-import.mhtml | warned | false | true |
| css-real-url.mhtml | extracted | false | true |
| css-real-url.mhtml | warned | false | true |
| export-0.doc | extracted | false | true |
| export-0.doc | warned | false | true |
| export-1.doc | extracted | false | true |
| export-1.doc | warned | false | true |
| export-2.doc | extracted | false | true |
| export-2.doc | warned | false | true |

## Refactor eval: `local_only` flag and shared budget

`TestRefactorEval` (synthetic data) on `origin/main` (`ee89eaea`) vs the refactor branch. Compare with `compare_refactor.py`; it exits 1 on any difference other than `mhtml` joining the `local_only` rows.

| Measure | Before | After | Same |
| --- | --- | --- | --- |
| mistral_formats | 26 | 26 | yes |
| catalog (non-flag fields) | 57 rows | 57 rows | yes |
| detected (`.mhtml`, `.mht`, `.doc`) | mhtml x3 | mhtml x3 | yes |
| coverage (`mhtml`, `epub`) | 2 rows | 2 rows | yes |
| catalog_local_only | docm, odp, vsd, vsdx | docm, odp, vsd, vsdx, mhtml | intended change |
| budget cases (224; 164 rejected) | 224 | 224 | all identical |
