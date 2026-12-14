#!/usr/bin/env bash
# Publishes a release on this project's GitHub repo, so updates and downloads
# survive a block of canalpeer.com. Once the files are up, adds the version
# file the apps ask the latest release for:
#
#   publish-github.sh desktop <version> <files...>   -> desktop.json
#   publish-github.sh android <version> <apk>        -> latest.json
#
# Needs `gh auth login` done once for each of the two accounts below; the
# active gh account is left alone.
set -euo pipefail
platform=$1 version=$2; shift 2
repo=imcanar/swarm tag=v$version # one release per version, every platform's files in it
GH_TOKEN=$(gh auth token --user "${repo%%/*}")
export GH_TOKEN
dl=https://github.com/$repo/releases/download/$tag

# A private repo's releases answer 404 to the apps, and the version files
# would send every install there.
if [ "$(gh repo view "$repo" --json visibility -q .visibility)" != PUBLIC ]; then
	echo "$repo is not public: nothing can download a release from it" >&2
	exit 1
fi

# CanalPeer's installs read their version file from canalpeer/canalpeer; Swarm must
# never write there (it would offer Swarm to them), whatever accounts gh holds.
put() { :; }

if assets=$(gh release view "$tag" -R "$repo" --json assets -q '.assets[].name' 2>/dev/null); then
	for f in "$@"; do
		if grep -qx "$(basename "$f")" <<<"$assets"; then
			echo "$(basename "$f") is already in $tag: bump VERSION" >&2
			exit 1
		fi
	done
	gh release upload "$tag" -R "$repo" "$@"
else
	notes=$(cd core && go run ./cmd/changelog notes "$version")
	# The apps ask the newest release for their version file, and a version may
	# come out on some platforms only: the others keep the file of the release
	# before, in from the start, until this version is published for them too.
	carried=$(mktemp -d)
	gh release download -R "$repo" -D "$carried" -p desktop.json -p latest.json # the latest release's
	gh release create "$tag" -R "$repo" --target master --title "Swarm $version" --notes "$notes" "$@" "$carried"/*.json
	rm -r "$carried"
	# The whole history, in English, where it has always been.
	put CHANGELOG.md "changelog $version" "$(cd core && go run ./cmd/changelog markdown)"
fi

case $platform in
desktop)
	file=desktop.json
	# Installed apps only take an archive signed with the key whose public half
	# they carry (updateKey). "sig2" signs each archive with its version and
	# platform, and is what every app after 1.0.0 demands; "sig", over the
	# archive alone, is all 1.0.0 knows, so it stays. Both go into
	# canalpeer-web's desktop.json as well.
	: "${CANALPEER_UPDATE_KEY:?the update signing key (made by core/cmd/sign gen)}"
	export CANALPEER_UPDATE_KEY
	sig() { (cd core && go run ./cmd/sign "../dist/Swarm-$version-$1"); }
	sig2() { (cd core && go run ./cmd/sign "../dist/Swarm-$version-$1" "$version" "$2"); }
	# One assignment per line: set -e only sees the last substitution of a line.
	sw=$(sig windows-x64.zip)
	sm=$(sig mac.zip)
	sx=$(sig linux-x64.tar.gz)
	sa=$(sig linux-arm64.tar.gz)
	tw=$(sig2 windows-x64.zip windows)
	tm=$(sig2 mac.zip mac)
	tx=$(sig2 linux-x64.tar.gz linuxX64)
	ta=$(sig2 linux-arm64.tar.gz linuxArm64)
	body=$(printf '{\n  "version": "%s",\n  "windows": "%s",\n  "windowsExe": "%s",\n  "mac": "%s",\n  "linuxX64": "%s",\n  "linuxArm64": "%s",\n  "sig": {"windows": "%s", "mac": "%s", "linuxX64": "%s", "linuxArm64": "%s"},\n  "sig2": {"windows": "%s", "mac": "%s", "linuxX64": "%s", "linuxArm64": "%s"}\n}\n' "$version" \
		"$dl/Swarm-$version-windows-x64.zip" "$dl/Swarm-$version-windows-x64.exe" "$dl/Swarm-$version-mac.zip" \
		"$dl/Swarm-$version-linux-x64.tar.gz" "$dl/Swarm-$version-linux-arm64.tar.gz" "$sw" "$sm" "$sx" "$sa" "$tw" "$tm" "$tx" "$ta")
	echo "$body" ;;
android)
	file=latest.json
	body=$(printf '{\n  "version": "%s",\n  "url": "%s"\n}\n' "$version" "$dl/Swarm-android.apk") ;;
*) echo "unknown platform $platform" >&2; exit 2 ;;
esac
tmp=$(mktemp -d)
printf '%s' "$body" >"$tmp/$file"
gh release upload "$tag" -R "$repo" --clobber "$tmp/$file"
rm -r "$tmp"
put "$file" "$platform $version" "$body"
echo "https://github.com/$repo/releases/latest/download/$file -> $version"
"$(dirname "$0")/release-downloads.sh" "$version" # the box of links above the asset list
