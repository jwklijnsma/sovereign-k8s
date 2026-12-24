#!/usr/bin/env python3
"""Accessibility check of the console: axe-core, WCAG 2.2 level A and AA, in
both themes, against the mock backend of the screenshots.

    python3 tools/screenshots/mock_server.py web/static &
    python3 tests/a11y.py

Needs Playwright for Python with Chromium (or CHROME=/path/to/chrome) and
"npm ci" in console-ui/ for axe-core. Automated rules find only part of the
problems; this guards against regressions, it does not certify conformance.
"""
import os
import pathlib
import sys

from playwright.sync_api import TimeoutError as PlaywrightTimeout
from playwright.sync_api import sync_playwright

AXE = pathlib.Path(__file__).resolve().parents[1] / "console-ui/node_modules/axe-core/axe.min.js"
BASE = os.environ.get("SK8S_A11Y_URL", "http://127.0.0.1:8765")
TAGS = ["wcag2a", "wcag2aa", "wcag21a", "wcag21aa", "wcag22aa"]
ROUTES = ["/overview", "/projects", "/events", "/r/nodes", "/r/nodepools", "/r/nodereplacements",
          "/r/clusteroperators", "/r/pods", "/r/pods/shop/orders-db-1", "/settings/clusteroperators", "/r/deployments", "/r/pvcs", "/r/kustomizations", "/r/ippools",
          "/settings"]


def main():
    found = {}  # (rule, element) -> [help, {"route (theme)"}]
    with sync_playwright() as p:
        kw = {"executable_path": os.environ["CHROME"]} if os.environ.get("CHROME") else {}
        browser = p.chromium.launch(**kw)
        for theme in ("light", "dark"):
            # bypass_csp: axe is injected as a script, which the console's CSP refuses.
            page = browser.new_page(viewport={"width": 1440, "height": 900}, color_scheme=theme, bypass_csp=True)
            page.add_init_script(f"localStorage.setItem('sk8s.theme', '{theme}'); localStorage.setItem('sk8s.ns', '')")
            for route in ROUTES:
                page.goto(f"{BASE}/#{route}")
                page.wait_for_load_state("networkidle")
                try:
                    page.wait_for_selector("main h1, main h2", timeout=15000)
                except PlaywrightTimeout:
                    sys.exit(f"{route} ({theme}): the page shows no heading")
                page.wait_for_timeout(1000)  # let lists render and transitions end
                page.add_script_tag(path=str(AXE))
                result = page.evaluate("tags => axe.run(document, {runOnly: {type: 'tag', values: tags}})", TAGS)
                for v in result["violations"]:
                    for node in v["nodes"]:
                        key = (v["id"], " ".join(map(str, node["target"])))
                        found.setdefault(key, [v["help"], set()])[1].add(f"{route} ({theme})")
            page.close()
        browser.close()
    for (rule, element), (text, where) in sorted(found.items()):
        print(f"FAIL {rule}: {text}\n     {element}\n     {', '.join(sorted(where))}")
    if found:
        sys.exit(f"{len(found)} accessibility violations")
    print(f"ok   no WCAG 2.2 A/AA violations found by axe on {len(ROUTES)} pages, light and dark")


if __name__ == "__main__":
    main()
