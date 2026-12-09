# Swarm brand

Swarm starts from CanalPeer 1.9.0. Its own name, mark and colours keep it
apart from CanalPeer: the GPL covers the code, not CanalPeer's name or logo.

## Mark

Peers (dots) on a golden-angle spiral converge on the live stream: a disk with
a play button cut out of it. Inner peers are bigger and solid, outer ones small
and faint, and none touches the disk.

- `swarm-mark.svg`: the full mark, for 64 px and up.
- `swarm-mark-small.svg`: fewer, bigger dots, for 48 px and under (settings,
  notifications, task bars).
- `swarm-mark-white.svg`: on video and photos.
- `icon-1024.png`, `icon-small-64.png`: the rounded-square app icon, for the
  desktop packages.
- `banner.png`: the top of the README (1280 x 400).
- `social-preview.png`: the image link previews show for the repository
  (1280 x 640), set in the repository's Settings > Social preview.

Every asset, the app icons and vectors included, comes from one geometry in
`scripts/brand-assets.py`. Change it there and run, from the repository root,
on a Mac (the PNGs are drawn by `scripts/brand-render.swift`):

```sh
python3 scripts/brand-assets.py
```

## Colours

| Name | Hex | Use |
|---|---|---|
| Honey | `#F2B33D` | The accent: the mark, buttons, focus on TV |
| Night | `#0E0F13` | App and video background; text on honey |
| Panel | `#17191F` | Cards, menus, sheets |
| Line | `#2A2E37` | Borders and dividers |
| Text | `#F1F2F4` | Titles and main text |
| Muted | `#A3A9B3` | Secondary text |
| Live | `#4CC38A` | A channel broadcasting now |

One accent only. Green means "live", never decoration.

## Type

The apps use Outfit (SIL Open Font License): Bold for the wordmark and titles.
The wordmark is "swarm", lower case, in Text on dark grounds.
