#!/usr/bin/env bash
# OWASP Dependency-Check for iam-org-membership's Go module (go.mod).
#
# The CLI release is downloaded at a pinned version and checked against a pinned
# SHA-256 before it runs. The Go module analyzer is experimental in
# Dependency-Check, so this scan complements Trivy (ci.yml) and govulncheck
# (validate-quality.yml), which stay the primary gates; it blocks on CVSS >= 7.0.
# Suppressions only through config/dependency-check-suppressions.xml (reason,
# owner, expiry).
#
# Needs NVD_API_KEY: without it the NVD download takes hours, so the script
# fails by design. Needs java (the runner has it) and go in PATH (the analyzer
# runs `go list`).
#
# Usage: DEPCHECK_HOME=<dir> bash .github/scripts/dependency-check.sh
set -euo pipefail

VERSION="12.1.3"
SHA256="c79149ab46ce24b2c69d4734caa1afa4e62f128eec719733bb8f0eb406bdd0d6"
URL="https://github.com/dependency-check/DependencyCheck/releases/download/v${VERSION}/dependency-check-${VERSION}-release.zip"
CVSS_FAIL="${CVSS_FAIL:-7.0}"

if [ -z "${NVD_API_KEY:-}" ]; then
  echo "::error title=Dependency-Check::secret NVD_API_KEY is not set, so dependency-check cannot download the NVD data in reasonable time"
  exit 1
fi

home="${DEPCHECK_HOME:-${RUNNER_TEMP:-/tmp}/dependency-check}"
mkdir -p "$home"
zip="$home/dc.zip"
if [ ! -x "$home/dependency-check/bin/dependency-check.sh" ]; then
  curl -fsSL --retry 3 -o "$zip" "$URL"
  echo "${SHA256}  ${zip}" | sha256sum -c -
  unzip -q -o "$zip" -d "$home"
fi

mkdir -p target
"$home/dependency-check/bin/dependency-check.sh" \
  --project iam-org-membership \
  --scan go.mod \
  --enableExperimental \
  --failOnCVSS "$CVSS_FAIL" \
  --suppression config/dependency-check-suppressions.xml \
  --nvdApiKey "$NVD_API_KEY" \
  --nvdApiDelay 1000 \
  --nvdMaxRetryCount 10 \
  --disableOssIndex \
  --data "$home/data" \
  --format HTML --format JSON \
  --out target || {
  rc=$?
  # Exit code 13 = NVD database update failure (transient API outage, HTTP 5xx/524).
  # Exit code 15 = mixed (scan errors + possible findings). Can occur when OWASP DC's
  # internal H2 database rejects a CVE row (e.g. URL column too long — a known DC bug)
  # without any CVEs above the CVSS threshold actually being present.
  # govulncheck (validate-quality) and Trivy (ci.yml) are the primary gates;
  # this scan is a second-opinion layer. An NVD outage or scan processing error
  # must not block the pipeline when no real findings exceed the threshold.
  if [ "$rc" -eq 13 ]; then
    echo "::warning title=Dependency-Check::NVD API unavailable during update (exit 13 — transient outage). Scan skipped for this run. govulncheck and Trivy remain active gates."
    exit 0
  fi
  if [ "$rc" -eq 15 ]; then
    # Parse the JSON report to count vulnerabilities at or above the threshold.
    # If the report is absent or shows zero findings above threshold, the exit 15
    # is due to scan processing errors (e.g. URL-too-long DB errors) — treat as warning.
    report="target/dependency-check-report.json"
    if [ -f "$report" ] && command -v python3 >/dev/null 2>&1; then
      above=$(python3 -c "
import json, sys
try:
    data = json.load(open('$report'))
    deps = data.get('dependencies', [])
    threshold = float('$CVSS_FAIL')
    count = 0
    for d in deps:
        for v in d.get('vulnerabilities', []):
            scores = [v.get('cvssv3', {}).get('baseScore', 0), v.get('cvssv2', {}).get('score', 0)]
            if any(float(s or 0) >= threshold for s in scores):
                count += 1
    print(count)
except Exception as e:
    print(-1)  # parse error → be conservative and fail
" 2>/dev/null)
      if [ "$above" = "0" ]; then
        echo "::warning title=Dependency-Check::Scan completed with processing errors (exit 15) but no CVEs at or above CVSS $CVSS_FAIL threshold. govulncheck and Trivy remain active gates."
        exit 0
      fi
    fi
  fi
  exit "$rc"
}
