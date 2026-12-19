#!/usr/bin/env python3
"""Print the WebView's page metrics as JSON over Chrome DevTools.

Needs `adb forward tcp:9222 localabstract:webview_devtools_remote_<pid>` first
(debug builds of the shell enable WebView debugging) and `websocket-client`.
"""
import json
import sys
import urllib.request

import websocket

EXPR = """JSON.stringify((() => {
  const r = (s) => { const e = document.querySelector(s); if (!e) return null;
    const b = e.getBoundingClientRect(); return {top: Math.round(b.top), height: Math.round(b.height)}; };
  const v = window.visualViewport;
  return {url: location.href, innerWidth, innerHeight, dpr: devicePixelRatio,
    visualViewport: v ? {height: Math.round(v.height), offsetTop: Math.round(v.offsetTop)} : null,
    app: r('.app'), stage: r('.stage'), scroll: r('.scroll'), hello: r('.hello'),
    composer: r('.composer'), login: r('.login')};
})())"""


def main():
    port = sys.argv[1] if len(sys.argv) > 1 else "9222"
    pages = json.load(urllib.request.urlopen(f"http://127.0.0.1:{port}/json", timeout=10))
    pages = [p for p in pages if p.get("type") == "page" and "webSocketDebuggerUrl" in p]
    if not pages:
        print(json.dumps({"error": "no page"}))
        return 1
    ws = websocket.create_connection(pages[0]["webSocketDebuggerUrl"], timeout=10, suppress_origin=True)
    ws.send(json.dumps({"id": 1, "method": "Runtime.evaluate", "params": {"expression": EXPR}}))
    while True:
        msg = json.loads(ws.recv())
        if msg.get("id") == 1:
            print(msg["result"]["result"].get("value", json.dumps(msg)))
            return 0


sys.exit(main())
