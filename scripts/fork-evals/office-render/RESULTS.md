# Office render eval results

Synthetic fixtures, 3 attempts per format, in the render-pdf image. Before is `bc27594e` (before the Office renditions PR #6); after is `ee45b43b`. Timings vary by host. Regenerate with the command in the eval's package comment.

Before = before, After = after.

### .doc

| Measure | Before | After | Delta |
| --- | --- | --- | --- |
| admitted_office_provider | 0 | 1 | +1 |
| admitted_other_provider | 0 | 0 | 0 |
| attempts | 3 | 3 | 0 |
| converted | 3 | 3 | 0 |
| failures | 0 | 0 | 0 |
| in_format_catalog | 1 | 1 | 0 |
| non_empty_text | 3 | 3 | 0 |
| p50_ms | 4328.418 | 4290.831 | -37.59 |
| p95_ms | 5910.244 | 6929.615 | +1019 |
| pages | 2 | 2 | 0 |

### .docm

| Measure | Before | After | Delta |
| --- | --- | --- | --- |
| admitted_office_provider | 0 | 1 | +1 |
| admitted_other_provider | 0 | 0 | 0 |
| attempts | 3 | 3 | 0 |
| converted | 0 | 3 | +3 |
| failures | 3 | 0 | -3 |
| in_format_catalog | 0 | 1 | +1 |
| non_empty_text | 0 | 3 | +3 |
| p50_ms | 0 | 4514.411 | +4514 |
| p95_ms | 0 | 4751.246 | +4751 |
| pages | 0 | 2 | +2 |

### .docx

| Measure | Before | After | Delta |
| --- | --- | --- | --- |
| admitted_office_provider | 0 | 1 | +1 |
| admitted_other_provider | 0 | 0 | 0 |
| attempts | 3 | 3 | 0 |
| converted | 3 | 3 | 0 |
| failures | 0 | 0 | 0 |
| in_format_catalog | 1 | 1 | 0 |
| non_empty_text | 3 | 3 | 0 |
| p50_ms | 4085.798 | 3681.667 | -404.1 |
| p95_ms | 4272.989 | 4152.511 | -120.5 |
| pages | 2 | 2 | 0 |

### .odp

| Measure | Before | After | Delta |
| --- | --- | --- | --- |
| admitted_office_provider | 0 | 1 | +1 |
| admitted_other_provider | 0 | 0 | 0 |
| attempts | 3 | 3 | 0 |
| converted | 0 | 3 | +3 |
| failures | 3 | 0 | -3 |
| in_format_catalog | 0 | 1 | +1 |
| non_empty_text | 0 | 3 | +3 |
| p50_ms | 0 | 3329.295 | +3329 |
| p95_ms | 0 | 3352.988 | +3353 |
| pages | 0 | 2 | +2 |

### .ods

| Measure | Before | After | Delta |
| --- | --- | --- | --- |
| admitted_office_provider | 1 | 1 | 0 |
| admitted_other_provider | 1 | 1 | 0 |
| attempts | 3 | 3 | 0 |
| converted | 3 | 3 | 0 |
| failures | 0 | 0 | 0 |
| in_format_catalog | 1 | 1 | 0 |
| non_empty_text | 3 | 3 | 0 |
| p50_ms | 3332.926 | 3239.361 | -93.57 |
| p95_ms | 3486.233 | 3397.808 | -88.43 |
| pages | 1 | 1 | 0 |

### .odt

| Measure | Before | After | Delta |
| --- | --- | --- | --- |
| admitted_office_provider | 0 | 1 | +1 |
| admitted_other_provider | 0 | 0 | 0 |
| attempts | 3 | 3 | 0 |
| converted | 3 | 3 | 0 |
| failures | 0 | 0 | 0 |
| in_format_catalog | 1 | 1 | 0 |
| non_empty_text | 3 | 3 | 0 |
| p50_ms | 3556.213 | 3655.788 | +99.57 |
| p95_ms | 3684.897 | 3669.676 | -15.22 |
| pages | 2 | 2 | 0 |

### .ppt

| Measure | Before | After | Delta |
| --- | --- | --- | --- |
| admitted_office_provider | 0 | 1 | +1 |
| admitted_other_provider | 0 | 0 | 0 |
| attempts | 3 | 3 | 0 |
| converted | 3 | 3 | 0 |
| failures | 0 | 0 | 0 |
| in_format_catalog | 1 | 1 | 0 |
| non_empty_text | 3 | 3 | 0 |
| p50_ms | 3376.227 | 3510.797 | +134.6 |
| p95_ms | 3418.756 | 3527.976 | +109.2 |
| pages | 2 | 2 | 0 |

### .rtf

| Measure | Before | After | Delta |
| --- | --- | --- | --- |
| admitted_office_provider | 0 | 1 | +1 |
| admitted_other_provider | 0 | 0 | 0 |
| attempts | 3 | 3 | 0 |
| converted | 3 | 3 | 0 |
| failures | 0 | 0 | 0 |
| in_format_catalog | 1 | 1 | 0 |
| non_empty_text | 3 | 3 | 0 |
| p50_ms | 3649.801 | 3675.771 | +25.97 |
| p95_ms | 3699.2 | 3763.991 | +64.79 |
| pages | 2 | 2 | 0 |

### .vsd

| Measure | Before | After | Delta |
| --- | --- | --- | --- |
| admitted_office_provider | 0 | 1 | +1 |
| admitted_other_provider | 0 | 0 | 0 |
| attempts | 3 | 3 | 0 |
| converted | 0 | 0 | 0 |
| failures | 3 | 3 | 0 |
| in_format_catalog | 0 | 1 | +1 |
| non_empty_text | 0 | 0 | 0 |
| p50_ms | 0 | 0 | 0 |
| p95_ms | 0 | 0 | 0 |
| pages | 0 | 0 | 0 |

### .vsdx

| Measure | Before | After | Delta |
| --- | --- | --- | --- |
| admitted_office_provider | 0 | 1 | +1 |
| admitted_other_provider | 0 | 0 | 0 |
| attempts | 3 | 3 | 0 |
| converted | 0 | 3 | +3 |
| failures | 3 | 0 | -3 |
| in_format_catalog | 0 | 1 | +1 |
| non_empty_text | 0 | 3 | +3 |
| p50_ms | 0 | 3218.582 | +3219 |
| p95_ms | 0 | 3255.589 | +3256 |
| pages | 0 | 1 | +1 |

### .xls

| Measure | Before | After | Delta |
| --- | --- | --- | --- |
| admitted_office_provider | 0 | 1 | +1 |
| admitted_other_provider | 0 | 0 | 0 |
| attempts | 3 | 3 | 0 |
| converted | 3 | 3 | 0 |
| failures | 0 | 0 | 0 |
| in_format_catalog | 1 | 1 | 0 |
| non_empty_text | 3 | 3 | 0 |
| p50_ms | 3314.795 | 3351.596 | +36.8 |
| p95_ms | 3334.156 | 3434.68 | +100.5 |
| pages | 1 | 1 | 0 |

### Changed samples

| Sample | Attribute | Before | After |
| --- | --- | --- | --- |
| synthetic.doc | reason_office_provider | unbounded_media_family | eligible |
| synthetic.docm | first_error | render PDF source rejected: render PDF source format is invalid | - |
| synthetic.docm | reason_office_provider | unbounded_media_family | eligible |
| synthetic.docx | reason_office_provider | unbounded_media_family | eligible |
| synthetic.odp | first_error | render PDF source rejected: render PDF source format is invalid | - |
| synthetic.odp | reason_office_provider | unbounded_media_family | eligible |
| synthetic.odt | reason_office_provider | unbounded_media_family | eligible |
| synthetic.ppt | reason_office_provider | unbounded_media_family | eligible |
| synthetic.rtf | reason_office_provider | unsupported_media_type | eligible |
| synthetic.rtf | reason_other_provider | unsupported_media_type | unbounded_media_family |
| synthetic.vsd | first_error | render PDF source rejected: render PDF source format is invalid | render PDF normalize stage failed: sandbox child failed |
| synthetic.vsd | reason_office_provider | unsupported_media_type | eligible |
| synthetic.vsd | reason_other_provider | unsupported_media_type | unbounded_media_family |
| synthetic.vsdx | first_error | render PDF source rejected: render PDF source format is invalid | - |
| synthetic.vsdx | reason_office_provider | unbounded_media_family | eligible |
| synthetic.xls | reason_office_provider | unbounded_media_family | eligible |

## Refactor eval: one Office runtime built at startup

`TestRefactorEval` (synthetic fixtures) run with this file copied into a checkout of `origin/main` (`e0b2972e`, before; its daemon and conversion code) and in the refactor branch (after), so both the daemon logs and the conversions come from the matching source, in the `docbank-lo-test` image (LibreOffice 26.2). Compare with `compare_refactor.py`; it exits 1 on any difference.

| Measure | Before | After | Same |
| --- | --- | --- | --- |
| startup log (qualified) | `INFO office renderer qualified status=qualified` | same | yes |
| startup log (unconfigured) | `WARN office renderer unavailable; Office rendition jobs will retry status=unconfigured` | same | yes |
| conversions (pages + text digest) | 11 fixtures (1 error) | 11 fixtures (1 error) | yes |

The one error is `.vsd` (`sandbox child failed`) on both sides: that image lacks Visio support. It is identical, so it does not affect the comparison.
