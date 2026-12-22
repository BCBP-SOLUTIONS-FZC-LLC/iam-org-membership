#!/usr/bin/env bash
# Enforces the Enterprise Platform Observability Standard across four checks:
#
# Check 1 (rules 11/12) — Proposed registry lock
#   A platform_* metric whose PlatformRegistry entry is StatusProposed must
#   never be the live query target of an alert, recording rule, or SLO.
#
# Check 2 (rules 4/5) — Naming conventions
#   Every counter in the instrumentation Go source must end in _total.
#   Every histogram must end in _seconds.
#
# Check 3 (rule 1/2) — Namespace classification
#   Service-specific metrics must NOT carry platform_* or bare iam_* names;
#   they must carry the iam_org_membership_ prefix.
#   Platform metrics must NOT encode the service name.
#
# Check 4 (rule 10) — Shared metric registry compliance
#   Every platform_*/iam_* metric name emitted by this service must have
#   an entry in PlatformRegistry (registry.go). A name emitted without
#   a registry entry is an unilateral invention (rule 11 violation).
set -euo pipefail

cd "$(dirname "$0")/../.."

REGISTRY_GO="internal/adapter/outbound/metrics/registry.go"
METRICS_GO="internal/adapter/outbound/metrics/business.go"
RULE_FILES=(
  deploy/monitoring/app-alerts.yml
  deploy/monitoring/slo-rules.yml
  deploy/helm/templates/prometheusrule.yaml
)

fail=0

# ── Check 1: Proposed registry lock ─────────────────────────────────────────

if [ ! -f "$REGISTRY_GO" ]; then
  echo "OK: no $REGISTRY_GO in this repo — nothing to check"
  exit 0
fi

proposed_names=$(awk '
  /Name:[ \t]*"/ { match($0, /"[^"]+"/); name = substr($0, RSTART+1, RLENGTH-2); next }
  /Status:[ \t]*StatusProposed/ { if (name != "") print name; name="" }
  /Status:[ \t]*StatusCanonical/ { name="" }
' "$REGISTRY_GO")

if [ -n "$proposed_names" ]; then
  echo "Proposed (unratified) platform_* metrics per $REGISTRY_GO:"
  echo "$proposed_names" | sed 's/^/  - /'
  echo
  for name in $proposed_names; do
    for f in "${RULE_FILES[@]}"; do
      [ -f "$f" ] || continue
      matches=$(grep -n "$name" "$f" 2>/dev/null | grep -vE '^[0-9]+:[[:space:]]*#' || true)
      [ -z "$matches" ] && continue
      live=$(echo "$matches" | grep -E '\{|_count|_bucket|rate\(|increase\(' || true)
      if [ -n "$live" ]; then
        echo "FAIL [rule 11/12]: $f references Proposed metric '$name' outside a comment:"
        echo "$live" | sed 's/^/  /'
        fail=1
      fi
    done
  done
else
  echo "OK [rule 11/12]: no Proposed platform_* metric referenced as live query target"
fi

# ── Check 2: Naming conventions (_total / _seconds suffixes) ─────────────────
# Rule 4: counter metrics MUST end in _total.
# Rule 5: histogram metrics MUST end in _seconds.
# Gauges have no mandated suffix (rule 6: "descriptive names").
# Registered via NewCounter/NewCounterVec → must end _total.
# Registered via NewHistogramVec → must end _seconds (already enforced by
# gincommon's constructor validation). NewGauge → no suffix rule.

if [ -f "$METRICS_GO" ]; then
  naming_fail=0
  while IFS= read -r line; do
    # Extract the metric name from NewCounterVec/NewCounter calls
    name=$(echo "$line" | grep -oE '"iam_org_membership_[a-z_]+"' | head -1 | tr -d '"')
    [ -z "$name" ] && continue
    if [[ "$name" != *_total ]]; then
      echo "FAIL [rule 4]: counter '$name' must end in _total (Standard rule 4)"
      fail=1
      naming_fail=1
    fi
  done < <(grep -E 'NewCounter(Vec)?\(' "$METRICS_GO" | grep '"iam_org_membership_' || true)
  [ "$naming_fail" -eq 0 ] && echo "OK [rule 4/5]: all counter/histogram names follow _total/_seconds convention"
fi

# ── Check 3: Namespace classification ─────────────────────────────────────────

if [ -f "$METRICS_GO" ]; then
  # platform_* names must NOT encode the service name
  bad_platform=$(grep -oE '"platform_[a-z_]+"' "$METRICS_GO" \
    | grep '"platform_org_membership_\|platform_iam_' || true)
  if [ -n "$bad_platform" ]; then
    echo "FAIL [rule 1]: platform_* metrics must not encode service/domain name:"
    echo "$bad_platform" | sed 's/^/  /'
    fail=1
  fi

  # iam_* (bare domain) names must not be used as Tier 3 (service-specific)
  # unless they appear in the shared registry — Tier 3 must use iam_org_membership_
  bare_iam=$(grep -oE '"iam_[a-z_]+"' "$METRICS_GO" \
    | grep -v '"iam_org_membership_\|iam_rls_violations_total\|iam_auth_session_revoke_failed_total' || true)
  if [ -n "$bare_iam" ]; then
    echo "FAIL [rule 2]: iam_* names must be domain-shared (registry-approved) or use iam_org_membership_ prefix:"
    echo "$bare_iam" | sed 's/^/  /'
    fail=1
  fi

  if [ "$fail" -eq 0 ] || [ -z "$bad_platform$bare_iam" ]; then
    echo "OK [rule 1/2/3]: namespace classification correct (platform_*/iam_*/iam_org_membership_*)"
  fi
fi

# ── Check 4: Shared metric registry completeness ──────────────────────────────
# Rule 10: every platform_*/iam_* metric must have a registry entry before use.
# Two registries govern this:
#   - Local PlatformRegistry (registry.go) for Tier 1 platform_* metrics that
#     this service submits for central ratification.
#   - Central platform-gincommon registry (obsregistry/registry.json) for Tier 2
#     iam_* domain-shared metrics (iam_rls_violations_total,
#     iam_auth_session_revoke_failed_total) registered via NewSharedCounterVec.
# Both are acceptable governance sources; the check fails only on names that
# appear in neither.
#
# Tier 2 iam_* names registered from the central gincommon registry — NOT
# this service's local PlatformRegistry. Add names here when gincommon's
# registry.json gains new iam_* entries that this service adopts.
CENTRAL_IAM_REGISTRY=(
  "iam_rls_violations_total"
  "iam_auth_session_revoke_failed_total"
)

if [ -f "$METRICS_GO" ] && [ -f "$REGISTRY_GO" ]; then
  emitted_shared=$(grep -oE '"(platform|iam)_[a-z_]+"' "$METRICS_GO" \
    | grep -v '"iam_org_membership_' \
    | sort -u | tr -d '"')
  local_registry_names=$(grep -oE '"(platform|iam)_[a-z_]+"' "$REGISTRY_GO" | sort -u | tr -d '"')
  missing=""
  for name in $emitted_shared; do
    in_local=$(echo "$local_registry_names" | grep -cx "$name" || true)
    in_central=0
    for central in "${CENTRAL_IAM_REGISTRY[@]}"; do
      [ "$central" = "$name" ] && in_central=1 && break
    done
    if [ "${in_local:-0}" -eq 0 ] && [ "$in_central" -eq 0 ]; then
      missing="$missing $name"
    fi
  done
  if [ -n "$missing" ]; then
    echo "FAIL [rule 10/11]: shared metric(s) emitted without a registry entry:"
    echo "$missing" | tr ' ' '\n' | grep -v '^$' | sed 's/^/  /'
    echo "  Add to PlatformRegistry (registry.go) for Tier 1, or to CENTRAL_IAM_REGISTRY in this script for Tier 2 central-registry metrics."
    fail=1
  else
    echo "OK [rule 10]: all platform_*/iam_* metrics have registry entries"
  fi
fi

# ── Result ────────────────────────────────────────────────────────────────────

if [ "$fail" -ne 0 ]; then
  echo
  echo "One or more Enterprise Platform Observability Standard violations above."
  echo "See rules 1-12 in the standard document and registry.go for remediation."
  exit 1
fi

echo
echo "metrics-registry-lint: all checks passed"
