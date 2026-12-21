#!/usr/bin/env bash
# Packages the Swarm iOS app as an unsigned .ipa: each viewer signs it
# with their own Apple ID (SideStore, AltStore, Sideloadly), so no Apple
# account of ours is in it.
#   package-ios.sh release  -> dist/Swarm-<v>-ios.ipa, privacy-checked, from HEAD
#   package-ios.sh test     -> dist/Swarm-<v>-ios-test.ipa, from the working tree,
#                              to try on a device; never published
#   package-ios.sh publish  -> attach the release .ipa to the GitHub release
set -euo pipefail
# Failures inside $(...) stop the script too (bash 4.4+; macOS's bash 3.2 lacks it).
shopt -s inherit_errexit 2>/dev/null || true
cd "$(dirname "$0")/.."
ROOT=$PWD
VERSION=$(cat ios/VERSION)
# The build number counts the builds (ios/BUILD_NUMBER holds the last one): no
# screen shows it, but iOS wants one in every app. It goes up with every package, test or release.
BUILD=$(( $(cat ios/BUILD_NUMBER) + 1 ))
export DEVELOPER_DIR=${DEVELOPER_DIR:-/Applications/Xcode.app/Contents/Developer}
ARCHIVE=ios/build/Swarm.xcarchive
STAGE=ios/build/ipa

# privacy_check fails if anything we ship names the person who built it:
# CANALPEER_PRIVATE is a grep -E pattern, such as "myuser|mysurname".
privacy_check() { # dir
	local hits rc=0
	hits=$(grep -rlaiE "${CANALPEER_PRIVATE:?set it to the words no build may contain, e.g. your user name}" "$1") || rc=$?
	# 1 is "nothing found"; 2 is grep failing (a bad pattern, an unreadable
	# file), which proves nothing: it must not pass as clean.
	if [ "$rc" -gt 1 ]; then
		echo "privacy check could not run (grep exit $rc)" >&2
		exit 1
	fi
	if [ -n "$hits" ]; then
		echo "privacy check failed, these files carry the builder's identity:" >&2
		echo "$hits" >&2
		exit 1
	fi
}

# build <ipa>: the app as the working tree has it, packaged.
build() {
	make ios-framework ios-project >/dev/null
	rm -rf "$ARCHIVE" "$STAGE"
	(cd ios && xcodebuild archive -project Swarm.xcodeproj -scheme Swarm -configuration Release \
		-destination generic/platform=iOS -archivePath "$ROOT/$ARCHIVE" \
		CODE_SIGNING_ALLOWED=NO CODE_SIGN_IDENTITY= DEVELOPMENT_TEAM= -quiet \
		CURRENT_PROJECT_VERSION="$BUILD")
	mkdir -p "$STAGE/Payload" dist
	cp -R "$ARCHIVE/Products/Applications/Swarm.app" "$STAGE/Payload/"
	# VLCKit carries two 32-bit copies too, for phones iOS 16 left behind: over half its size.
	local vlc=$STAGE/Payload/Swarm.app/Frameworks/MobileVLCKit.framework/MobileVLCKit
	lipo "$vlc" -thin arm64 -output "$vlc.arm64" && mv "$vlc.arm64" "$vlc"
	# VLCKit is LGPL-2.1: its notice ships with the app (Outfit's OFL is in Fonts/).
	cp ios/Vendor/COPYING.txt "$STAGE/Payload/Swarm.app/VLCKit-COPYING.txt"
	privacy_check "$STAGE/Payload"
	rm -f "$1" && (cd "$STAGE" && zip -qr -X "$ROOT/$1" Payload)
	echo "$BUILD" > ios/BUILD_NUMBER
	echo "$1 (build $BUILD)"
}

# A release is what HEAD holds, with its notes written: as `make release`.
release() {
	test -z "$(git status --porcelain)" || { echo "commit or stash first: releases build from HEAD" >&2; exit 1; }
	(cd core && go run ./cmd/changelog ready "$VERSION")
	local ipa=dist/Swarm-$VERSION-ios.ipa commit
	commit=$(git rev-parse HEAD)
	build "$ipa"
	# What publish checks: the commit this very file was built from.
	echo "$commit $(shasum -a 256 "$ipa" | cut -d' ' -f1)" > "$ipa.commit"
}

# from_head fails unless the .ipa is the one `release` built from what HEAD
# holds. Only ios/BUILD_NUMBER may have changed since: building writes it.
from_head() { # ipa
	local commit sha
	[ -f "$1.commit" ] || { echo "$1 does not say what it was built from: run release again" >&2; exit 1; }
	read -r commit sha < "$1.commit"
	[ "$sha" = "$(shasum -a 256 "$1" | cut -d' ' -f1)" ] ||
		{ echo "$1 is not the file release built: run release again" >&2; exit 1; }
	git diff --quiet "$commit" HEAD -- . ':(exclude)ios/BUILD_NUMBER' ||
		{ echo "$1 was built from $commit and HEAD is not the same: run release again" >&2; exit 1; }
}

test_build() { build "dist/Swarm-$VERSION-ios-test.ipa"; }

publish() {
	# Swarm's iPhone app looks for updates in this project's GitHub releases
	# only (HomeView.swift, releasesAPI): the .ipa goes into the release of its version.
	local f=Swarm-$VERSION-ios.ipa repo=imcanar/swarm tag=v$VERSION
	[ -f "dist/$f" ] || { echo "dist/$f missing: run release first" >&2; exit 1; }
	from_head "dist/$f"
	GH_TOKEN=$(gh auth token --user "${repo%%/*}")
	export GH_TOKEN
	local assets
	assets=$(gh release view "$tag" -R "$repo" --json assets -q '.assets[].name') ||
		{ echo "$tag is not released on $repo yet: release the other apps first" >&2; exit 1; }
	if grep -qx "$f" <<<"$assets"; then
		echo "$f is already in $tag: bump ios/VERSION" >&2
		exit 1
	fi
	gh release upload "$tag" "dist/$f" -R "$repo"
	echo "https://github.com/$repo/releases/download/$tag/$f"
	echo "size $(stat -f %z "dist/$f") sha256 $(shasum -a 256 "dist/$f" | cut -d' ' -f1)"
	scripts/release-downloads.sh # the latest release's box links this .ipa
}

case "${1:-}" in
	release) release ;;
	test) test_build ;;
	publish) publish ;;
	*) echo "usage: $0 release|test|publish" >&2; exit 2 ;;
esac
