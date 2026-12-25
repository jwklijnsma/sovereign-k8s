"""Per-package Go coverage from a cover profile, with a floor per package.

    python3 tests/go_coverage.py coverage.out [--summary FILE]

Prints a table (Markdown, so it can go into $GITHUB_STEP_SUMMARY) and exits 1
when a package drops below its floor. Raise a floor when you add tests; a
package without one only has to have tests at all once it has code.
"""
import argparse
import collections
import sys

MODULE = "github.com/jwklijnsma/sovereign-k8s/"

# Floors in percent of statements. Keep them a little under the current value.
FLOORS = {
    "internal/autoscaler": 75,
    "internal/bundle": 73,
    "internal/console": 75,
    "internal/kube": 85,
    "internal/operator": 75,
    "internal/pve": 80,
    "internal/updater": 70,
}
# main packages and the embed package have no logic worth a unit test.
EXEMPT = {"cmd/sk8s-autoscaler", "cmd/sk8s-console", "cmd/sk8s-operator", "cmd/sk8s-updater", "web"}


def parse(lines):
    """Return {package: [covered, total]} statements from a cover profile."""
    blocks = {}
    for line in lines:
        line = line.strip()
        if not line or line.startswith("mode:"):
            continue
        loc, stmts, count = line.rsplit(" ", 2)
        # The same block shows up once per test binary with -coverpkg; count it once.
        prev = blocks.get(loc, (int(stmts), 0))
        blocks[loc] = (int(stmts), max(prev[1], int(count)))
    pkgs = collections.defaultdict(lambda: [0, 0])
    for loc, (stmts, count) in blocks.items():
        pkg = loc.split(":", 1)[0].rsplit("/", 1)[0].removeprefix(MODULE)
        pkgs[pkg][1] += stmts
        if count > 0:
            pkgs[pkg][0] += stmts
    return dict(pkgs)


def report(pkgs, floors=None, exempt=None):
    """Return (markdown, failures)."""
    floors = FLOORS if floors is None else floors
    exempt = EXEMPT if exempt is None else exempt
    rows, failures = [], []
    covered = total = 0
    for pkg in sorted(set(pkgs) | set(floors)):
        c, t = pkgs.get(pkg, (0, 0))
        covered, total = covered + c, total + t
        pct = 100.0 * c / t if t else 0.0
        floor = floors.get(pkg)
        if pkg in exempt:
            status = "exempt"
        elif floor is None:
            status = "no floor" if c else "**no tests**"
            if not c and t:
                failures.append(f"{pkg}: {t} statements and no test covers any of them")
        elif pct + 1e-9 < floor:
            status = f"**below {floor}%**"
            failures.append(f"{pkg}: {pct:.1f}% < floor {floor}%")
        else:
            status = f"ok (floor {floor}%)"
        rows.append(f"| `{pkg}` | {pct:.1f}% | {c}/{t} | {status} |")
    pct = 100.0 * covered / total if total else 0.0
    md = "\n".join([
        "### Go unit test coverage",
        "",
        "| Package | Coverage | Statements | Status |",
        "|---|---:|---:|---|",
        *rows,
        f"| **total** | **{pct:.1f}%** | {covered}/{total} | |",
        "",
    ])
    return md, failures


def main(argv=None):
    ap = argparse.ArgumentParser()
    ap.add_argument("profile")
    ap.add_argument("--summary", help="append the Markdown table to this file")
    args = ap.parse_args(argv)
    with open(args.profile) as f:
        md, failures = report(parse(f))
    print(md)
    if args.summary:
        with open(args.summary, "a") as f:
            f.write(md + "\n")
    for msg in failures:
        print(f"::error title=Go coverage::{msg}")
    return 1 if failures else 0


if __name__ == "__main__":
    sys.exit(main())
