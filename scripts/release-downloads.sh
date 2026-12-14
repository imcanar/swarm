#!/usr/bin/env bash
# Puts the Downloader tip for TVs and a download box at the top of a release's
# notes, above GitHub's alphabetical asset list: one row per platform, linking
# the file people install. The version files and the zip that Windows self-updaters fetch
# stay out of it. A platform this release has no file for links the newest
# release that has one (the iPhone keeps its own version). Run again, it
# replaces its own box.
#
#   release-downloads.sh [version]   (default: the latest release)
set -euo pipefail
repo=imcanar/swarm
GH_TOKEN=${GH_TOKEN:-$(gh auth token --user "${repo%%/*}")}
export GH_TOKEN
tag=v${1:-}
[ "$tag" = v ] && tag=$(gh api "repos/$repo/releases/latest" --jq .tag_name)

# name<TAB>url, this release's files first, then every release's, newest first.
mine=$(gh api "repos/$repo/releases/tags/$tag" --jq '.assets[] | "\(.name)\t\(.browser_download_url)"')
all=$(gh api "repos/$repo/releases?per_page=100" --jq '.[] | select(.draft | not) | .assets[] | "\(.name)\t\(.browser_download_url)"')

link() { # <asset name, grep -E> [label] -> a markdown link, or nothing
	local line
	line=$(printf '%s\n%s\n' "$mine" "$all" | grep -E "^$1"$'\t' | head -1) || return 0
	printf '[%s](%s)' "${2:-${line%%$'\t'*}}" "${line#*$'\t'}"
}
row() { # <label> <cell>: only rows that have something to download
	[ -n "$2" ] && printf '| %s | %s |\n' "$1" "$2"
	return 0
}

apk=$(link 'Swarm-android\.apk')
ipa=$(link 'Swarm-[0-9.]+-ios\.ipa')
mac=$(link 'Swarm-[0-9.]+-mac\.zip')
exe=$(link 'Swarm-[0-9.]+-windows-x64\.exe')
x64=$(link 'Swarm-[0-9.]+-linux-x64\.tar\.gz' x64)
arm=$(link 'Swarm-[0-9.]+-linux-arm64\.tar\.gz' ARM64)
linux=$x64
[ -n "$x64" ] && [ -n "$arm" ] && linux="$x64 · $arm" || linux=${x64:-$arm}

box=$(
	echo '<!-- downloads -->'
	if [ -n "$apk" ]; then
		echo '> [!TIP]'
		echo '> **📺 Fire TV · Android TV:** in the **Downloader** app, type **`9900840`** to install Swarm. It always gets the latest `Swarm-android.apk`.'
		echo
	fi
	echo '| | Download |'
	echo '|---|---|'
	row '🤖 **Android**' "$apk"
	row '🍎 **iPhone · iPad**' "${ipa:+$ipa · install it with Sideloadly or AltStore}"
	row '💻 **Mac**' "$mac"
	row '🪟 **Windows**' "$exe"
	row '🐧 **Linux**' "$linux"
	echo '<!-- /downloads -->'
)

# The notes without a previous box, nor a Downloader tip outside it (1.0.0).
notes=$(gh release view "$tag" -R "$repo" --json body -q .body | python3 -I -c '
import re, sys
s = sys.stdin.read()
s = re.sub(r"<!-- downloads -->.*?<!-- /downloads -->\s*", "", s, flags=re.S)
s = re.sub(r"\A> \[!TIP\]\n(?:>.*\n)*?>.*9900840.*\n\s*", "", s)
print(s.strip())
')
printf '%s\n\n%s\n' "$box" "$notes" | gh release edit "$tag" -R "$repo" --notes-file - >/dev/null
echo "https://github.com/$repo/releases/tag/$tag: download box"
