"""Markdown summary of JUnit XML reports, for $GITHUB_STEP_SUMMARY.

    python3 tests/junit_summary.py TITLE report.xml [more.xml ...]

Lists the totals and every failed or errored test with the first lines of its
message. Exits 0 always; the test step itself decides pass or fail.
"""
import sys
import xml.etree.ElementTree as ET


def summarize(title, paths):
    tests = failures = errors = skipped = 0
    failed = []
    for path in paths:
        try:
            root = ET.parse(path).getroot()
        except (OSError, ET.ParseError) as e:
            failed.append((path, "report", f"could not read report: {e}"))
            continue
        for case in root.iter("testcase"):
            tests += 1
            for kind in ("failure", "error"):
                el = case.find(kind)
                if el is not None:
                    if kind == "failure":
                        failures += 1
                    else:
                        errors += 1
                    msg = (el.get("message") or el.text or "").strip().splitlines()
                    name = f"{case.get('classname', '')} {case.get('name', '')}".strip()
                    failed.append((name, kind, " / ".join(msg[:3])[:300]))
            if case.find("skipped") is not None:
                skipped += 1
    passed = tests - failures - errors - skipped
    icon = "✅" if not (failures or errors) and tests else "❌"
    lines = [f"### {icon} {title}", "", f"{tests} tests: {passed} passed, {failures} failed, {errors} errors, {skipped} skipped", ""]
    if failed:
        lines += ["| Test | Result | Message |", "|---|---|---|"]
        lines += [f"| `{n}` | {k} | {m.replace('|', chr(92) + '|')} |" for n, k, m in failed]
        lines.append("")
    return "\n".join(lines)


if __name__ == "__main__":
    if len(sys.argv) < 3:
        sys.exit(__doc__)
    print(summarize(sys.argv[1], sys.argv[2:]))
