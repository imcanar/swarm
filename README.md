<p align="center">
  <a href="README.md"><img alt="English" src="https://img.shields.io/badge/Language-English-F2B33D?style=for-the-badge&labelColor=17191F"></a>
  <a href="README.es.md"><img alt="Español" src="https://img.shields.io/badge/Idioma-Español-17191F?style=for-the-badge&labelColor=17191F"></a>
</p>

<p align="center">
  <img src="brand/banner.png" alt="Swarm: live AceStream channels, peer to peer, on iPhone, Fire TV, Android, Windows, Mac and Linux" width="100%">
</p>

<p align="center"><b>Live channels, straight from the swarm. No server, no engine, no account.</b></p>

<p align="center">
  <a href="https://github.com/imcanar/swarm/releases/latest"><img alt="Download" src="https://img.shields.io/badge/⬇%20download-latest%20release-F2B33D?style=flat-square&labelColor=17191F"></a>
  <a href="#-download"><img alt="Fire TV: Downloader code 9900840" src="https://img.shields.io/badge/📺%20Fire%20TV-Downloader%20code%209900840-F2B33D?style=flat-square&labelColor=17191F"></a>
  <img alt="Platforms" src="https://img.shields.io/badge/platforms-iPhone%20·%20Fire%20TV%20·%20Android%20·%20Windows%20·%20Mac%20·%20Linux-F2B33D?style=flat-square&labelColor=17191F">
  <img alt="Peer to peer" src="https://img.shields.io/badge/peer--to--peer-no%20server-A3A9B3?style=flat-square&labelColor=17191F">
  <img alt="No account" src="https://img.shields.io/badge/account-none-A3A9B3?style=flat-square&labelColor=17191F">
  <a href="LICENSE"><img alt="License: GPL-3.0" src="https://img.shields.io/badge/license-GPL--3.0-A3A9B3?style=flat-square&labelColor=17191F"></a>
  <img alt="Made with Go" src="https://img.shields.io/badge/core-Go-A3A9B3?style=flat-square&labelColor=17191F&logo=go&logoColor=F2B33D">
</p>

<p align="center">
  <a href="#-download">⬇&nbsp;Download</a> ·
  <a href="#-features">✨&nbsp;Features</a> ·
  <a href="#-how-it-works">🐝&nbsp;How it works</a> ·
  <a href="#-privacy">🔒&nbsp;Privacy</a> ·
  <a href="#-building">🛠&nbsp;Building</a> ·
  <a href="docs/DEVELOPMENT.md">📖&nbsp;Docs</a>
</p>

<p align="center">
  <a href="https://github.com/imcanar/swarm/releases/latest"><img src="docs/screenshots/hero.png" alt="Swarm on iPhone: Channels, Watch and Settings" width="860"></a>
</p>
<p align="center"><sub>Swarm on iPhone: your channel lists, paste-and-watch, and settings. The same app runs on Fire TV, Android, Windows, Mac and Linux.</sub></p>

---

**Swarm** plays AceStream live channels on your own devices. Each one joins the
swarm itself, gets the stream from other viewers and passes it on: no server in
between and no AceStream engine to install.

## ⬇ Download

<table align="center"><tr><td align="center">
<h3>📺 Fire TV · Android TV</h3>
In the <b>Downloader</b> app, type the code<br>
<h1><code>9900840</code></h1>
and press <b>Install</b>. It always gets the latest version.<br>
<sub>Or open <a href="https://aftv.news/9900840">aftv.news/9900840</a> on any browser.</sub>
</td></tr></table>

Every platform ships together, with one version, on the
[**Releases**](https://github.com/imcanar/swarm/releases/latest) page.

| | Platform | File | How to install |
|:-:|---|---|---|
| 📺 | **Fire TV · Android TV** | `Swarm-android.apk` | In the Downloader app, type **9900840**. Or `adb install`. |
| 🤖 | **Android phone** | `Swarm-android.apk` | Open the APK and allow installing from that source. |
| 📱 | **iPhone · iPad** | `Swarm-<version>-ios.ipa` | Sign and install it with Sideloadly, AltStore or SideStore. |
| 🪟 | **Windows** | `Swarm-<version>-windows-x64.exe` | Run it. It carries its own player. |
| 🍎 | **Mac** (Apple silicon) | `Swarm-<version>-mac.zip` | Unzip it and move `Swarm.app` to Applications. |
| 🐧 | **Linux** (x64 · arm64) | `Swarm-<version>-linux-<arch>.tar.gz` | Unpack it and run `swarm`. It plays with your distribution's `mpv`. |

> [!NOTE]
> The iPhone app is not on the App Store. The `.ipa` is unsigned: a sideloading
> tool signs it with your own Apple ID. With a free Apple ID it must be signed
> again every 7 days.

> [!TIP]
> **Coming from CanalPeer?** Swarm installs next to it and keeps its own data.
> To bring your lists, export them in CanalPeer's settings and import the file
> in Swarm's.

## ✨ Features

<table>
  <tr>
    <td width="50%" valign="top">
      <h3>▶️ Paste and watch</h3>
      A content id or an <code>acestream://</code> link is all it takes. Links open straight in the player.
    </td>
    <td width="50%" valign="top">
      <h3>📋 Channel lists</h3>
      Import M3U lists from a link, a file or pasted text. Groups, logos, favourites and search, with a green or red dot for channels someone is sharing right now.
    </td>
  </tr>
  <tr>
    <td valign="top">
      <h3>🗓 What's on now</h3>
      Add an XMLTV guide and every channel shows the programme on air, with its progress.
    </td>
    <td valign="top">
      <h3>🔀 Switch without leaving</h3>
      A channel panel inside the player: swipe on iPhone, Page Up / Page Down or the <code>c</code> panel on the desktop.
    </td>
  </tr>
  <tr>
    <td valign="top">
      <h3>🖼 Picture in Picture</h3>
      On iPhone, leave the app and the channel keeps playing in a floating window. On the desktop, <code>p</code> shrinks the player to a corner, on top of every window.
    </td>
    <td valign="top">
      <h3>📺 Made for the TV</h3>
      Fire TV and Android TV first, remote-friendly. Send a channel from your phone to the TV, or to any DLNA TV.
    </td>
  </tr>
  <tr>
    <td valign="top">
      <h3>🎚 You choose what you share</h3>
      Normal, limited or no upload. An optional VPN (Cloudflare WARP) for networks that block peer-to-peer.
    </td>
    <td valign="top">
      <h3>💾 Backups and languages</h3>
      Every list in one file, to move them to another device. English and Spanish everywhere; French, German, Italian and Portuguese on Android.
    </td>
  </tr>
</table>

## 🐝 How it works

```mermaid
flowchart LR
    L["📋 Your list or link"] --> C
    subgraph D["Your device"]
        C["Swarm core (Go)<br/>finds peers, checks pieces"] -->|"local MPEG-TS stream"| P["Player<br/>ExoPlayer · VLCKit · mpv"]
    end
    T["Trackers"] -. "who has the channel" .-> C
    C <-->|"pieces of the stream"| S(("🐝 Other viewers"))
```

A Go core shared by every app speaks the AceStream protocol. It finds peers
through the channel's trackers, checks each piece against the channel's
signature when the channel has one, and serves the stream on the device itself.
Each app plays that stream with its platform's player.

## 🔒 Privacy

- **No account**, and your lists stay on your device: they are only downloaded
  from the links you give.
- **Peer-to-peer means your IP is visible** to the trackers and the other
  viewers, as with any P2P app. The VPN option hides it behind Cloudflare WARP.
- **Anonymous stats**, which you can turn off in the desktop app: a random
  install id when the app opens, and which channel starts playing.

Everything each app sends, and where, is listed in
[docs/DEVELOPMENT.md](docs/DEVELOPMENT.md#what-the-apps-send).

## 🛠 Building

```sh
make test            # Go core
make desktop-test    # desktop app
make android-apk     # Android debug build (needs the Android SDK, NDK and JDK 21)
make ios-project     # iPhone: the Xcode project (needs Xcode, gomobile and XcodeGen)
```

How the code is laid out, how each platform is built and how releases are made:
[**docs/DEVELOPMENT.md**](docs/DEVELOPMENT.md). The mark, colours and type:
[**brand/**](brand/README.md).

## ❤️ Credits

Swarm is built on [CanalPeer](https://github.com/pineda89/canalpeer) 1.9.0 and,
like it, is free software under the
[GNU General Public License, version 3](LICENSE). It plays video with
[mpv](https://mpv.io) (GPL), [VLCKit](https://code.videolan.org/videolan/VLCKit)
(LGPL) and [Media3 ExoPlayer](https://github.com/androidx/media), and is set in
[Outfit](https://fonts.google.com/specimen/Outfit) (SIL Open Font License).

> [!IMPORTANT]
> Swarm is not affiliated with AceStream. It comes with no channels: you bring
> the lists and links you want to watch.
