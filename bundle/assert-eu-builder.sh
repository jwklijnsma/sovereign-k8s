#!/usr/bin/env bash
# Refuses to build a bundle anywhere but on a declared EU/EEA builder.
# The builder declares where it is with SK8S_BUILD_COUNTRY (ISO code, e.g.
# NL) in its environment - for a GitHub runner in the runner's .env file -
# and GitHub-hosted runners (which run in US data centres) are never used.
set -euo pipefail
eu="AT BE BG HR CY CZ DK EE FI FR DE GR HU IE IT LV LT LU MT NL PL PT RO SK SI ES SE IS LI NO"
country=${SK8S_BUILD_COUNTRY:-}
if [ "${RUNNER_ENVIRONMENT:-}" = github-hosted ]; then
  echo "::error::Refusing to build on a GitHub-hosted runner: images must be built in the EU." >&2
  exit 1
fi
if [ -z "$country" ] || ! grep -qw -- "$country" <<< "$eu"; then
  echo "::error::SK8S_BUILD_COUNTRY='$country' is not an EU/EEA country code. Set it on the builder (runner .env), e.g. SK8S_BUILD_COUNTRY=NL." >&2
  exit 1
fi
echo "EU builder: ${SK8S_BUILDER_NAME:-$(hostname)} in $country"
