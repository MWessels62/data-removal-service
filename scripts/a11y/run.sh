#!/usr/bin/env bash
# Runs the web UI against fictional data, then the axe-core scan over its
# pages. usage: scripts/a11y/run.sh [chrome-binary]
set -euo pipefail
root=$(cd "$(dirname "$0")/../.." && pwd)
work=$(mktemp -d)
pids=()
trap 'kill "${pids[@]}" 2>/dev/null || true; rm -rf "$work"' EXIT

chrome=${1:-${CHROME:-$(command -v google-chrome || command -v chromium || echo "/Applications/Google Chrome.app/Contents/MacOS/Google Chrome")}}

(cd "$root" && go build -o "$work/delistd" ./cmd/delistd && go run ./scripts/a11y/seed "$work/home")
(cd "$root/scripts/a11y" && npm ci --silent)

HOME="$work/home" "$work/delistd" serve -p 3999 >"$work/serve.log" 2>&1 & pids+=($!)
for _ in $(seq 50); do curl -fs -o /dev/null "localhost:3999/" && break; sleep 0.2; done

ui=http://localhost:3999
node "$root/scripts/a11y/scan.mjs" "$chrome" \
  $ui/ $ui/brokers $ui/pipeline "$ui/pipeline?view=actions" "$ui/pipeline?view=requests" $ui/pipeline/check $ui/pipeline/search \
  "$ui/pipeline/search?site=truepeoplesearch&error=Not+recorded" $ui/pipeline/advance $ui/login $ui/brokers/usphonebook/timeline $ui/complaints/usphonebook $ui/history $ui/tasks $ui/settings $ui/automation
