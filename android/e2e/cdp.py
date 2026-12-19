#!/usr/bin/env python3
"""Print the WebView's page metrics as JSON over Chrome DevTools.

  cdp.py [PORT]          page metrics (viewport, key elements, ancestors of .app)
  cdp.py [PORT] probe    the same, then with candidate CSS fixes injected one at
                         a time, to see which one gives .app its height

Needs `adb forward tcp:9222 localabstract:webview_devtools_remote_<pid>` first
(debug builds of the shell enable WebView debugging) and `websocket-client`.
"""
import json
import sys
import time
import urllib.request

import websocket

MEASURE = """(() => {
  const r = (s) => { const e = document.querySelector(s); if (!e) return null;
    const b = e.getBoundingClientRect(); return {top: Math.round(b.top), height: Math.round(b.height)}; };
  const v = window.visualViewport;
  const chain = [];
  for (let e = document.querySelector('.app'); e; e = e.parentElement) {
    const c = getComputedStyle(e);
    chain.push([e.tagName + (e.id ? '#' + e.id : '') + (e.className ? '.' + e.className : ''),
      Math.round(e.getBoundingClientRect().height), c.height, c.display, c.position, c.overflowY]);
  }
  return {url: location.href, innerWidth, innerHeight, dpr: devicePixelRatio,
    visualViewport: v ? {height: Math.round(v.height), offsetTop: Math.round(v.offsetTop)} : null,
    app: r('.app'), stage: r('.stage'), scroll: r('.scroll'), hello: r('.hello'),
    composer: r('.composer'), login: r('.login'), bodyClass: document.body.className,
    sheets: document.styleSheets.length, dvh: CSS.supports('height', '100dvh'), chain};
})()"""

CSS_EXPERIMENTS = {
    "app-100dvh": ".app{height:100dvh !important}",
    "app-100vh": ".app{height:100vh !important}",
    "app-innerHeight-px": None,  # filled in from window.innerHeight
}

JS_EXPERIMENTS = {
    "resize-event": "window.dispatchEvent(new Event('resize'))",
    "viewport-meta-without-cover": (
        "document.querySelector('meta[name=viewport]').content = 'width=device-width, initial-scale=1'"),
}


class Page:
    def __init__(self, port):
        pages = json.load(urllib.request.urlopen(f"http://127.0.0.1:{port}/json", timeout=10))
        pages = [p for p in pages if p.get("type") == "page" and "webSocketDebuggerUrl" in p]
        if not pages:
            raise SystemExit(json.dumps({"error": "no page"}))
        self.port = port
        self.connect()

    def connect(self):
        pages = json.load(urllib.request.urlopen(f"http://127.0.0.1:{self.port}/json", timeout=10))
        pages = [p for p in pages if p.get("type") == "page" and "webSocketDebuggerUrl" in p]
        self.ws = websocket.create_connection(pages[0]["webSocketDebuggerUrl"], timeout=10, suppress_origin=True)
        self.n = 0

    def eval(self, expr):
        self.n += 1
        self.ws.send(json.dumps({"id": self.n, "method": "Runtime.evaluate",
                                 "params": {"expression": expr, "returnByValue": True}}))
        while True:
            msg = json.loads(self.ws.recv())
            if msg.get("id") == self.n:
                return msg["result"]["result"].get("value", msg)


def main():
    port = sys.argv[1] if len(sys.argv) > 1 else "9222"
    page = Page(port)
    out = page.eval(MEASURE)
    if len(sys.argv) > 2 and sys.argv[2] == "probe":
        probes = {}

        def record(name):
            m = page.eval(MEASURE)
            probes[name] = {"app": m["app"], "scroll": m["scroll"], "composer": m["composer"]}

        for name, css in CSS_EXPERIMENTS.items():
            if css is None:
                css = ".app{height:" + str(page.eval("innerHeight")) + "px !important}"
            page.eval("(() => { const s = document.createElement('style'); s.id = 'probe'; s.textContent = %s; document.head.append(s); })()" % json.dumps(css))
            record(name)
            page.eval("document.getElementById('probe').remove()")
        for name, js in JS_EXPERIMENTS.items():
            page.eval(js)
            time.sleep(1)
            record(name)
        # Last, since it replaces the page: does a fresh load lay out correctly?
        try:
            page.eval("location.reload()")
        except Exception:
            pass
        time.sleep(6)
        try:
            page.connect()
            record("after-reload")
        except Exception as e:  # noqa: BLE001
            probes["after-reload"] = {"error": str(e)[:100]}
        out["probes"] = probes
    print(json.dumps(out))
    return 0


sys.exit(main())
