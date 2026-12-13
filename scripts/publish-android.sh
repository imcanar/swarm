#!/usr/bin/env bash
# Builds a signed Android release from the current tree as dist/Swarm-android.apk
# and adds it to this version's GitHub release, with the latest.json installed
# copies ask for (scripts/publish-github.sh). Swarm publishes nowhere else.
#
# VERSION is shared by every app (major.minor.patch) and a release file is never
# replaced: an APK already in the release stops here.
set -euo pipefail
cd "$(dirname "$0")/.."
set -a
# The maintainer's own folder, outside the repo, with release.env: the APK signing
# key's path and password (CANALPEER_KEYSTORE, CANALPEER_KEYSTORE_PASSWORD).
# Losing that key means installed copies can no longer be updated.
: "${CANALPEER_SECRETS:?the folder with release.env}"
source "$CANALPEER_SECRETS/release.env"
set +a
: "${CANALPEER_KEYSTORE:?release.env must set it} ${CANALPEER_KEYSTORE_PASSWORD:?release.env must set it}"
version=$(cat VERSION)
# One name in every release, so releases/latest/download/Swarm-android.apk is always
# the newest (the link a Downloader code points at); the release's tag says which version.
apk="Swarm-android.apk"
make android-release
mkdir -p dist
cp android/app/build/outputs/apk/release/app-release.apk "dist/$apk"
scripts/publish-github.sh android "$version" "dist/$apk"
