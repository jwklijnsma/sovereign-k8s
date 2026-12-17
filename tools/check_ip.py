#!/usr/bin/env python3
"""Keep third-party branding and code out of the repository.

This project borrows the *ideas* of other products (an OpenShift-style console), never their
assets or code. CI runs this check so that a stray logo, screenshot of someone else's product or
copied source file cannot slip in. See NOTICE and docs/legal.md.

Checks (all on tracked files):
  1. No image or font file is named after Red Hat or OpenShift, except the Red Hat fonts that
     PatternFly bundles under the SIL Open Font License.
  2. No SVG mentions Red Hat or OpenShift (a logo would).
  3. No source file carries a copyright line of Red Hat (a copied file would). Generated
     third-party licence bundles are skipped.
  4. Every production npm dependency uses a licence from the allow list below.
"""

import json
import pathlib
import re
import subprocess
import sys

ROOT = pathlib.Path(__file__).resolve().parent.parent
BRAND = re.compile(r"red[ _-]?hat|openshift", re.IGNORECASE)
ASSET_EXT = {
    ".svg",
    ".png",
    ".jpg",
    ".jpeg",
    ".gif",
    ".webp",
    ".ico",
    ".woff",
    ".woff2",
    ".ttf",
    ".otf",
}
OFL_FONTS = re.compile(r"^RedHat(Display|Text|Mono)VF(-Italic)?-[\w-]+\.woff2$")
SKIP_COPYRIGHT = {"NOTICE", "LICENSE", "web/static/licenses.md", "tools/check_ip.py"}
SOURCE_EXT = {
    ".go",
    ".ts",
    ".tsx",
    ".js",
    ".css",
    ".py",
    ".sh",
    ".yml",
    ".yaml",
    ".j2",
    ".html",
}
LICENSES_OK = {
    "MIT",
    "ISC",
    "BSD-2-Clause",
    "BSD-3-Clause",
    "Apache-2.0",
    "0BSD",
    "CC0-1.0",
    "Unlicense",
    "BlueOak-1.0.0",
    "PSF-2.0",
    "Python-2.0",
}


def tracked() -> list[str]:
    out = subprocess.run(
        ["git", "ls-files", "-z"], cwd=ROOT, check=True, capture_output=True, text=True
    ).stdout
    return [f for f in out.split("\0") if f]


def main() -> int:
    bad: list[str] = []
    for f in tracked():
        p = ROOT / f
        if not p.is_file():
            continue
        ext = p.suffix.lower()
        if ext in ASSET_EXT and BRAND.search(p.name) and not OFL_FONTS.match(p.name):
            bad.append(f"{f}: asset named after Red Hat / OpenShift")
        if ext == ".svg" and BRAND.search(p.read_text(errors="ignore")):
            bad.append(f"{f}: SVG mentions Red Hat / OpenShift (a logo?)")
        if ext in SOURCE_EXT and f not in SKIP_COPYRIGHT:
            for n, line in enumerate(p.read_text(errors="ignore").splitlines(), 1):
                if re.search(r"copyright", line, re.IGNORECASE) and re.search(
                    r"red ?hat", line, re.IGNORECASE
                ):
                    bad.append(f"{f}:{n}: copyright line of Red Hat (copied code?)")
    lock = ROOT / "console-ui" / "package-lock.json"
    if lock.exists():
        for name, meta in json.loads(lock.read_text()).get("packages", {}).items():
            if name and not meta.get("dev") and meta.get("license") not in LICENSES_OK:
                bad.append(
                    f"{name}: npm licence {meta.get('license')!r} is not on the allow list"
                )
    for line in bad:
        print(f"::error::{line}")
    if bad:
        print(f"{len(bad)} problem(s). See NOTICE and docs/legal.md.", file=sys.stderr)
        return 1
    print("ok: no third-party branding or code found")
    return 0


if __name__ == "__main__":
    sys.exit(main())
