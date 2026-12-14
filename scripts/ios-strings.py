#!/usr/bin/env python3
"""Writes the iPhone app's Localizable.strings from Android's strings.xml, so
every text has one copy and both apps say the same in the same languages,
plus the iPhone app's own texts (ios/texts/values*/strings.xml). It stops when a
language lacks one of those, as Android's StringsTest does with Android's."""
import pathlib
import re
import xml.etree.ElementTree as ET

root = pathlib.Path(__file__).resolve().parent.parent


def read(xml):
    out = {}
    if not xml.exists():
        return out
    for s in ET.parse(xml).getroot().iter("string"):
        v = (s.text or "").replace("\\'", "'")
        assert "\\" not in v, f"{xml}: {s.get('name')} has an escape this script does not convert"
        out[s.get("name")] = v
    return out


own_en = read(root / "ios/texts/values/strings.xml")
for xml in sorted((root / "android/app/src/main/res").glob("values*/strings.xml")):
    lang = xml.parent.name.removeprefix("values").lstrip("-") or "en"
    texts = read(xml)
    dup = texts.keys() & own_en.keys()
    assert not dup, f"ios/texts repeats Android's {sorted(dup)}"
    own = read(root / "ios/texts" / xml.parent.name / "strings.xml")
    diff = own.keys() ^ own_en.keys()
    assert not diff, f"ios/texts/{xml.parent.name} and ios/texts/values differ in {sorted(diff)}"
    texts.update(own)
    lines = []
    for name, v in texts.items():
        v = re.sub(r"%(\d+\$)?s", r"%\1@", v)  # Foundation's formats: %@ for text,
        v = re.sub(r"%(\d+\$)?d", r"%\1lld", v)  # %lld for Swift's 64-bit integers
        lines.append('"%s" = "%s";\n' % (name, v.replace('"', '\\"')))
    out = root / "ios/Swarm" / f"{lang}.lproj" / "Localizable.strings"
    out.parent.mkdir(exist_ok=True)
    out.write_text("".join(lines), encoding="utf-8")
    # The Info.plist texts iOS shows itself, in the same languages.
    plist = {"NSLocalNetworkUsageDescription": texts["ns_local_network"]}
    (out.parent / "InfoPlist.strings").write_text(
        "".join('"%s" = "%s";\n' % (k, v.replace('"', '\\"')) for k, v in plist.items()), encoding="utf-8")
