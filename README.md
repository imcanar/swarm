<p align="center">
  <img src="brand/banner.png" alt="Swarm: live AceStream channels, peer to peer, on iPhone, Fire TV, Android, Windows, Mac and Linux" width="100%">
</p>

<p align="center">
  <a href="https://github.com/imcanar/swarm/releases/latest"><img alt="Download" src="https://img.shields.io/badge/download-latest-F2B33D?style=flat-square&labelColor=17191F"></a>
  <img alt="Platforms" src="https://img.shields.io/badge/iPhone%20·%20Fire%20TV%20·%20Android%20·%20Windows%20·%20Mac%20·%20Linux-17191F?style=flat-square">
  <a href="LICENSE"><img alt="License: GPL-3.0" src="https://img.shields.io/badge/license-GPL--3.0-F2B33D?style=flat-square&labelColor=17191F"></a>
</p>

<p align="center">
  <b>English</b> · <a href="README.es.md">Español</a>
</p>

**Swarm** plays AceStream live channels on your own devices. Each one joins the
swarm itself, gets the stream from other viewers and passes it on, with no
server in between and no AceStream engine to install.

## Features

- **Paste and watch.** A content id or an `acestream://` link is all it takes.
  Links open straight in the player.
- **Channel lists.** Import M3U lists from a link, a file or pasted text. Swarm
  shows their groups, logos and what is on now (XMLTV guide), with a green or
  red dot for channels that have someone sharing them right now. Lists can be
  searched and starred into Favourites.
- **Channel panel in the player.** Switch channel without leaving the video: a
  swipe on iPhone, Page Up / Page Down or the `c` panel on the desktop.
- **Picture in Picture on iPhone.** Leave the app and the channel keeps playing
  in a floating window.
- **Made for the TV.** Fire TV and Android TV first, remote-friendly. Send a
  channel from your phone to the TV, or to any DLNA TV.
- **Backups.** Every list in one file, to move them to another device.
- **You choose how much you share.** Normal, limited or no upload. An optional
  VPN (Cloudflare WARP) for networks that block peer-to-peer.
- **English and Spanish.** The Android app also speaks French, German, Italian
  and Portuguese.

## Screenshots

<p align="center">
  <img src="docs/screenshots/iphone-watch.png" alt="Watch: paste a content id or link" width="30%">
  &nbsp;
  <img src="docs/screenshots/iphone-channels.png" alt="Channels: import an M3U list" width="30%">
  &nbsp;
  <img src="docs/screenshots/iphone-settings.png" alt="Settings: VPN and backup of the lists" width="30%">
</p>

## Download

Every platform ships together with one version, on the
[Releases](https://github.com/imcanar/swarm/releases/latest) page.

| Platform | File | How to install |
|---|---|---|
| **Fire TV / Android TV** | `Swarm-<version>-android.apk` | Sideload it, for example with the Downloader app or `adb install`. |
| **Android phone** | `Swarm-<version>-android.apk` | Open the APK and allow installing from that source. |
| **iPhone / iPad** | `Swarm-<version>-ios.ipa` | Unsigned: sign and install it with Sideloadly, AltStore or SideStore. |
| **Windows** | `Swarm-<version>-windows-x64.exe` | Run it. It carries its own player. |
| **Mac** (Apple silicon) | `Swarm-<version>-mac.zip` | Unzip and move `Swarm.app` to Applications. |
| **Linux** (x64, arm64) | `Swarm-<version>-linux-<arch>.tar.gz` | Unpack and run `swarm`. It plays with your distribution's `mpv`. |

The apps check this repository for new versions. The desktop app will update
itself once releases are signed; until then it tells you a new one is out.

## How it works

```
 your device ──┐
               ├──  AceStream swarm  ──  other viewers
  tracker  ────┘        (P2P)
```

A Go core shared by every app speaks the AceStream protocol: it finds peers
through the channel's trackers, checks each piece against the channel's
signature when the channel has one, and serves the stream on the device as a
local MPEG-TS stream. Each app plays that stream: ExoPlayer on Android, VLCKit
on iPhone, mpv on the desktop.

Trackers and other viewers see your IP address, as with any peer-to-peer app.
What each app sends, and where, is listed in
[docs/DEVELOPMENT.md](docs/DEVELOPMENT.md#what-the-apps-send).

## Building

```sh
make test            # Go core
make desktop-test    # desktop app
make android-apk     # Android debug build (needs the Android SDK, NDK and JDK 21)
```

The layout, the build steps for each platform and how releases are made are in
[docs/DEVELOPMENT.md](docs/DEVELOPMENT.md). The mark and colours are in
[brand/](brand/README.md).

## Credits

Swarm is built on [CanalPeer](https://github.com/pineda89/canalpeer) 1.9.0 and,
like it, is free software under the
[GNU General Public License, version 3](LICENSE). It plays video with
[mpv](https://mpv.io) (GPL), [VLCKit](https://code.videolan.org/videolan/VLCKit)
(LGPL) and [ExoPlayer / Media3](https://github.com/androidx/media), and is set
in [Outfit](https://fonts.google.com/specimen/Outfit) (SIL Open Font License).

Swarm is not affiliated with AceStream. It holds no channels of its own: you
bring the lists and links you want to watch.
