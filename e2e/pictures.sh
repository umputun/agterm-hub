#!/bin/bash
# takes all pictures of the page, with made-up tasks, and puts those of the README into docs/images.
# for the ones that show a window of agterm it starts a copy of the app with an id, a socket and a state folder of its
# own, so the one in use is not touched.
# usage: e2e/pictures.sh DIR, a folder for all of them in full size
set -euo pipefail

out=$(mkdir -p "$1" && cd "$1" && pwd)
cd "$(dirname "$0")/.."
# the path of a socket can have about 100 characters, too few for the usual temporary folder
tmp=$(mktemp -d /tmp/hubwin.XXXXXX)
app=$tmp/agterm.app
pid=
finish() {
  if [ -n "$pid" ]; then
    kill "$pid" 2>/dev/null || true
    while kill -0 "$pid" 2>/dev/null; do sleep 0.1; done
  fi
  # the staged page ends with its folder
  rm -rf "${tmp:?}"
  wait || true
}
trap finish EXIT

ctl() { "$app/Contents/MacOS/agtermctl" "$@" --socket "$tmp/state/agterm.sock" </dev/null; }
plist() { /usr/libexec/PlistBuddy -c "$1" "$app/Contents/Info.plist"; }
until_true() {
  for _ in $(seq 100); do
    if "$@" >/dev/null 2>&1; then return; fi
    sleep 0.2
  done
  echo "waited in vain for: $*" >&2
  cat "$tmp/hold.log" >&2
  exit 1
}

go test -tags 'e2e shots' -count=1 -timeout 100s -run TestShots ./e2e/ -shots "$out"
go test -tags 'e2e shots' -count=1 -timeout 300s -run TestHold ./e2e/ -hold "$tmp/address" >"$tmp/hold.log" 2>&1 &

cp -R /Applications/agterm.app "$app"
plist 'Set :CFBundleIdentifier com.example.agterm-shots'
# the copy looks for no update, and the Mac opens no link or file in it
for key in SUFeedURL CFBundleURLTypes CFBundleDocumentTypes; do plist "Delete :$key" 2>/dev/null || true; done
codesign --force --deep -s - "$app" 2>/dev/null

# with a folder of windows agterm does not take this for its first start
mkdir -p "$tmp"/state/windows "$tmp"/{app,api,site}
drop=()
while IFS= read -r name; do drop+=(-u "$name"); done < <(env | grep -oE '^(CLAUDE|AGTERM|GHOSTTY|ANTHROPIC)[A-Z_]*' | sort -u)
env ${drop[@]+"${drop[@]}"} open -n -g --env AGTERM_STATE_DIR="$tmp/state" "$app"
until_true ctl tree
pid=$(ps ax -o pid=,comm= | awk -v end="$app/Contents/MacOS/agterm" 'substr($0, length($0) - length(end) + 1) == end { print $1 }')
until_true test -s "$tmp/address"

first=$(ctl tree --json | jq -r '.result.tree.workspaces[0].id')
begin() { ctl session new --no-select --command 'sleep 600' "$@"; }
under() { ctl session status "$3" --target "$(begin --parent "$1" --name "$2")" >/dev/null; }
hub=$(begin --workspace root --name agterm-hub --cwd "$tmp")
work=$(ctl workspace new work)
open_source=$(ctl workspace new 'open source')
one=$(begin --workspace "$work" --name app --cwd "$tmp/app")
begin --workspace "$work" --name api --cwd "$tmp/api" >/dev/null
two=$(begin --workspace "$open_source" --name site --cwd "$tmp/site")
under "$one" 'slow search' active
under "$one" 'review PR 42' blocked
under "$one" 'sign-in button' blocked
under "$two" 'dark docs' active
under "$two" 'move examples' idle
under "$two" 'release notes' active
ctl session status blocked --target "$hub" >/dev/null
ctl session select --target "$hub" >/dev/null
ctl workspace delete --target "$first" >/dev/null
ctl window resize "$(ctl window list --json | jq -r '.result.windows[0].id')" --width 1424 --height 835 >/dev/null
ctl sidebar width 230 >/dev/null

number=$(swift - "$pid" <<'SWIFT'
import CoreGraphics
import Foundation

let all = CGWindowListCopyWindowInfo([.optionOnScreenOnly], kCGNullWindowID) as! [[String: Any]]
let own = all.first { $0["kCGWindowOwnerPID"] as? Int == Int(CommandLine.arguments[1]) }
print(own!["kCGWindowNumber"]!)
SWIFT
)
# nothing tells when a window has drawn what it was told to
picture() {
  sleep 2
  screencapture -x -o -l "$number" "$out/$1.png"
}

ctl session overlay open --url "$(cat "$tmp/address")" --js --chromeless --pane left --target "$hub" >/dev/null
picture window
ctl session status idle --target "$hub" >/dev/null
ctl sidebar hide >/dev/null
picture window-closed

cat >"$tmp/cards.json" <<'JSON'
[{"kind": "question", "text": "What should happen with PR 42?", "lines": "13", "options": [
  {"label": "Approve and merge", "description": "the open case is rare, and the next upload repairs it", "recommended": true},
  {"label": "Ask for the fix first", "description": "the author adds the check to this PR"},
  {"label": "Post nothing", "description": "it stays as it is"}]},
 {"kind": "question", "text": "Is three the right number of tries?", "lines": "17", "options": [
  {"label": "Yes", "description": "most failures are gone at the second one", "recommended": true},
  {"label": "Make it a setting"}]}]
JSON
asks=$(ctl tree --json | jq -r '.result.tree.workspaces[].sessions[] | select(.name == "review PR 42").id')
review=$(ctl review open "$tmp/decision.md" --cards "$tmp/cards.json" --title 'Decision: app PR 42, retry a failed upload' \
  --target "$asks" --size-percent 95)
ctl review move "$review" --target "$hub" >/dev/null
ctl review answer "$review" A1 --pick 'Approve and merge' >/dev/null
picture review

mkdir -p docs/images
for name in window question review autopilot github chat settings-prompts; do
  magick "$out/$name.png" +dither -colors 256 -strip "PNG8:docs/images/$name.png"
done
