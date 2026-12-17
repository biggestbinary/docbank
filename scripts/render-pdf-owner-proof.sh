#!/usr/bin/env bash
# Run the Render PDF owner proofs inside the image built from
# .github/docker/render-pdf/Dockerfile.
#
# usage: render-pdf-owner-proof.sh <recipe-sha256> <goroot> <repo>
#
# The image is built locally by the caller and tagged with the recipe digest.
# This script refuses an image whose recorded recipe digest differs from the
# Dockerfile in <repo>, so a stale or foreign image cannot satisfy the proof.
# It never pulls or pushes an image.
set -euo pipefail

recipe=${1:?recipe sha256}
goroot=${2:?GOROOT}
repo=${3:?repository}
image="docbank-render-pdf:recipe-${recipe:0:16}"

actual="$(sha256sum "$repo/.github/docker/render-pdf/Dockerfile" | cut -d' ' -f1)"
if [ "$actual" != "$recipe" ]; then
  echo "::error::Dockerfile digest $actual differs from the requested recipe $recipe." >&2
  exit 1
fi
labelled="$(docker image inspect --format '{{ index .Config.Labels "org.docbank.render-pdf.recipe-sha256" }}' "$image")"
if [ "$labelled" != "$recipe" ]; then
  echo "::error::Image $image records recipe '$labelled', not $recipe; refusing it." >&2
  exit 1
fi

# Optional offline mode: DOCBANK_RENDER_PDF_MODCACHE names a populated Go module
# cache that is mounted read-only; module downloads are then disabled.
extra=()
if [ -n "${DOCBANK_RENDER_PDF_MODCACHE:-}" ]; then
  extra=(--volume "$DOCBANK_RENDER_PDF_MODCACHE:/modcache:ro" --env GOMODCACHE=/modcache --env GOPROXY=off)
fi

exec docker run --rm -i --privileged --pull=never \
  --volume "$repo:/src:ro" --volume "$goroot:/goroot:ro" \
  --workdir /home/proof/work \
  --env GOROOT=/goroot --env GOTOOLCHAIN=local --env GOFLAGS="-trimpath -buildvcs=false" \
  --env GOPATH=/home/proof/go --env GOCACHE=/home/proof/.cache/go-build \
  --env GOPROXY="${GOPROXY:-https://proxy.golang.org|direct}" \
  "${extra[@]}" \
  --env DOCBANK_TEST_REQUIRE_SANDBOX=1 \
  --env DOCBANK_TEST_LIBREOFFICE_EXECUTABLE=/usr/lib/libreoffice/program/soffice.bin \
  --env CGO_ENABLED=0 \
  "$image" bash -s <<'IN_IMAGE'
set -eu
export PATH=/goroot/bin:$PATH
if [ -e /proc/sys/kernel/unprivileged_userns_clone ]; then
  sysctl -w kernel.unprivileged_userns_clone=1
fi
if [ -e /proc/sys/user/max_user_namespaces ]; then
  sysctl -w user.max_user_namespaces=15000
fi
if [ -e /proc/sys/kernel/apparmor_restrict_unprivileged_userns ]; then
  sysctl -w kernel.apparmor_restrict_unprivileged_userns=0
fi
# The proofs write beside the sources, so run on a private copy owned by the
# unprivileged user; the mounted checkout is never modified.
mkdir -p "$GOPATH" "$GOCACHE" /home/proof/work
cp -a /src/. /home/proof/work/
chown -R proof:proof /home/proof
cd /home/proof/work
exec setpriv --reuid=proof --regid=proof --init-groups env HOME=/home/proof bash -eu -c '
command -v pdftoppm
command -v prlimit
go test -tags fts5 -v ./document/pagerender/ ./internal/processing/ -run "^(TestRealRuntimeInspectAndRenderPDFAndPNG|TestRealPageWorkerPublishesVerifiedImagesAndResumesExactJobs|TestRealPageAPIBackupRestoreAndGC)\$" -count=1
go test -tags fts5 -v -p 1 \
  ./internal/pdfproduction/ ./internal/processing/ \
  ./internal/api/ ./internal/daemonconn/ -run "^(TestAlign(QualifiedFont|FontProof)|TestNativeFont|TestNativeSource|TestNativeGeometryPipeline|TestInspectNativeTextFromInspection|TestRedaction|TestNativeRedaction(Render|Whitespace)|TestNumberedRedaction|TestNumberedDownload)" -count=1
log=$(mktemp)
if ! go test -tags fts5 -json ./cmd/docbank/ -run "^(TestNativePDF(Preparation|Redaction|RedactionRecovery)CLI|TestNumberedNativePDFCLI|TestNumberedRecipientPackageCLI)\$" -count=1 > "$log"; then
  cat "$log"
  exit 1
fi
cat "$log"
python3 -I - "$log" <<PY
import json, sys
events = [json.loads(line) for line in open(sys.argv[1])]
for name in ("TestNativePDFPreparationCLI", "TestNativePDFRedactionCLI",
             "TestNativePDFRedactionRecoveryCLI", "TestNumberedNativePDFCLI",
             "TestNumberedRecipientPackageCLI"):
    outcomes = [event["Action"] for event in events
                if event.get("Test") == name and event["Action"] in ("pass", "fail", "skip")]
    if outcomes != ["pass"]:
        raise SystemExit(f"{name}: expected one unskipped pass, got {outcomes}")
PY
go test -tags fts5 -v ./document/internal/providerutil/sandbox/ ./document/trafilatura/ -count=1
go test -tags fts5 -v ./document/renderpdf/ -run "^TestLibreOffice" -count=1
go test -tags fts5 -v ./document/mistral/ -run "^(TestDOCXLibreOfficeRoute|TestRenderLaneLibreOfficeRoute)\$" -count=1
'
IN_IMAGE
