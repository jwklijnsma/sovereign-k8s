"""Take the console screenshots for the docs from the mock backend.

    python3 tools/screenshots/mock_server.py web/static &
    python3 tools/screenshots/take.py docs/assets

Needs Playwright for Python and a Chrome/Chromium (CHROME=/path/to/chrome).
"""
import os
import sys
import time

from playwright.sync_api import sync_playwright

OUT = sys.argv[1] if len(sys.argv) > 1 else "docs/assets"
# file name, console route, theme[, button to click first]
SHOTS = [
    ("console-overview", "/overview", "light"),
    ("console-overview-dark", "/overview", "dark"),
    ("console-clusteroperators", "/r/clusteroperators", "light"),
    ("console-nodepool", "/r/nodepools", "light"),
    ("console-calico", "/r/ippools", "light"),
    ("console-cilium", "/r/ciliumlbpools", "light"),
    ("console-gitops", "/r/kustomizations", "light"),
    ("console-metallb", "/r/metallbpools", "light"),
    ("console-nodes", "/r/nodes", "light"),
    ("console-node-replace", "/r/nodes", "light", "Replace nodes"),
    ("console-node-replacements", "/r/nodereplacements", "light"),
    ("console-node-template", "/settings", "light", "Build new template"),
]

with sync_playwright() as p:
    browser = p.chromium.launch(executable_path=os.environ.get("CHROME") or None, args=["--no-sandbox"])
    for name, route, theme, *click in SHOTS:
        ctx = browser.new_context(viewport={"width": 1440, "height": 900}, device_scale_factor=1,
                                  color_scheme="dark" if theme == "dark" else "light")
        page = ctx.new_page()
        page.add_init_script(f"try{{localStorage.setItem('sk8s.theme','{theme}');localStorage.setItem('sk8s.ns','')}}catch(e){{}}")
        page.goto("http://127.0.0.1:8765/#" + route)
        page.wait_for_load_state("networkidle")
        time.sleep(1.2)
        if click:
            page.get_by_role("button", name=click[0], exact=True).click()
            time.sleep(0.6)
        page.screenshot(path=f"{OUT}/{name}.png")
        print("wrote", f"{OUT}/{name}.png")
        ctx.close()
    browser.close()
