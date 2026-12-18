---
last_edited: 2026-12-18
title: Local layout, tables and OCR
description: Read scanned PDFs, tables and images through a Docling Serve that runs on this machine.
---

# Local layout, tables and OCR

The built-in `local-layout` profile reads PDFs, PNG and JPEG images through a
[Docling Serve](https://github.com/docling-project/docling-serve) that is
already running on this machine. Docling finds each page's reading order,
turns tables into Markdown tables and runs OCR on pages without a text layer,
so scanned documents become searchable without leaving the host.

Docbank never starts, installs or supervises Docling Serve. It only connects
to the loopback address you configure, and refuses any other address, so the
profile runs at the `local_process` trust boundary and needs no consent beyond
the vault's own.

## Run Docling Serve

Install Docling Serve and its models once, in a directory you own:

```sh
uv venv docling && . docling/bin/activate
uv pip install docling-serve
docling-tools models download layout tableformer rapidocr -o models
```

If the RapidOCR download fails, place the RapidOCR ONNX detection,
classification and recognition models yourself and point Docling Serve at them
with `DOCLING_SERVE_CUSTOM_OCR_PRESETS`, using a preset named `auto` of kind
`rapidocr`.

Start it on loopback with an API key, without remote services or plugins:

```sh
export DOCLING_SERVE_API_KEY="$(openssl rand -hex 24)"
export DOCLING_SERVE_ARTIFACTS_PATH="$PWD/models"
export DOCLING_SERVE_ENABLE_REMOTE_SERVICES=false
export DOCLING_SERVE_ALLOW_EXTERNAL_PLUGINS=false
export HF_HUB_OFFLINE=1
docling-serve run --host 127.0.0.1 --port 5001
```

## Configure docbank

Add the server to `$DOCBANK_HOME/config.toml` and restart the daemon:

```toml
[local_layout]
engine = "docling-serve"
endpoint = "http://127.0.0.1:5001"
api_key_env = "DOCLING_SERVE_API_KEY"
```

`endpoint` must be a loopback IP or `localhost` with an explicit port.
`api_key_env` names the environment variable the daemon reads the key from;
omit it when the server has no key. If the server is not running when the
daemon starts, the daemon logs a warning and jobs wait for the server.

## Process a document

```sh
docbank processing plan /scans/memo.pdf --profile local-layout
docbank processing build /scans/memo.pdf --profile local-layout \
  --plan-fingerprint <plan> --consent
docbank rendition window /scans/memo.pdf --profile local-layout
```

The plan shows `layout.local-v1` at the `local_process` boundary. Each PDF page
becomes one page unit with a page locator. An image is one page.

## OCR warnings

A rendition with any OCR page carries `machine_ocr`. When Docling cannot read a
page, the rendition keeps the placeholder `[OCR failed for page N]` on that page
and carries `partial_ocr_failure` and `degraded_provenance`. When Docling
reports an error on a page but still returns its text, the text is kept, the
page is marked incomplete and the rendition carries `degraded_provenance`. A
blank image keeps the placeholder `[No readable text on page 1]`. A page with no
readable text is omitted with the reason `no_readable_text`, and the rendition
is marked partial. The structured `layout-evidence.json` artifact records each
page's provenance: `native_text`, `ocr` or `ocr_failed_placeholder`.

The `pages` coverage report is unchanged by this profile: it still describes
the built-in `docbank-pdf-text` profile.
