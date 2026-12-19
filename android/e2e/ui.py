#!/usr/bin/env python3
"""Tiny uiautomator-dump helper for android/e2e/run.sh.

  ui.py center DUMP [--class C] [--index N] [--text SUB] [--desc SUB]
      print "x y", the centre of the Nth node matching the filters (-1 is the last)
  ui.py has DUMP SUBSTRING
      exit 0 if any node's text or content-desc contains SUBSTRING
  ui.py webview DUMP
      print "left top right bottom" of the first android.webkit.WebView
"""
import re
import sys
import xml.etree.ElementTree as ET


def bounds(node):
    m = re.match(r"\[(\d+),(\d+)\]\[(\d+),(\d+)\]", node.get("bounds", ""))
    return tuple(int(v) for v in m.groups()) if m else None


def nodes(path):
    return [n for n in ET.parse(path).getroot().iter("node") if bounds(n)]


def main(argv):
    cmd, dump = argv[1], argv[2]
    rest = argv[3:]
    if cmd == "has":
        needle = rest[0].lower()
        for n in nodes(dump):
            if needle in (n.get("text", "") + " " + n.get("content-desc", "")).lower():
                return 0
        return 1
    if cmd == "webview":
        for n in nodes(dump):
            if n.get("class") == "android.webkit.WebView":
                print(*bounds(n))
                return 0
        return 1
    if cmd == "center":
        opts = {"--class": None, "--index": "0", "--text": None, "--desc": None}
        for i in range(0, len(rest), 2):
            opts[rest[i]] = rest[i + 1]
        hits = []
        for n in nodes(dump):
            if opts["--class"] and n.get("class") != opts["--class"]:
                continue
            if opts["--text"] and opts["--text"].lower() not in n.get("text", "").lower():
                continue
            if opts["--desc"] and opts["--desc"].lower() not in n.get("content-desc", "").lower():
                continue
            hits.append(n)
        idx = int(opts["--index"])  # negative counts from the end
        if not -len(hits) <= idx < len(hits):
            return 1
        l, t, r, b = bounds(hits[idx])
        print((l + r) // 2, (t + b) // 2)
        return 0
    return 2


sys.exit(main(sys.argv))
