"""Turns `go test -json` output into a JUnit XML report (standard library only,
so CI needs no extra download).

    go test -json ./... | python3 tests/gojson_junit.py report.xml

Echoes the test output to stdout as it goes, so the log reads like plain
`go test -v`. Exit status is 0; `go test`'s own exit status decides.
"""
import json
import sys
import xml.etree.ElementTree as ET


def convert(lines, echo=None):
    suites = {}  # package -> {"tests": {name: case}, "time": float, "output": [...]}
    for raw in lines:
        try:
            ev = json.loads(raw)
        except ValueError:
            if echo:
                echo.write(raw)
            continue
        pkg = ev.get("Package", "")
        s = suites.setdefault(pkg, {"tests": {}, "time": 0.0, "output": [], "action": None})
        test = ev.get("Test")
        action = ev.get("Action")
        if action == "output":
            out = ev.get("Output", "")
            if echo:
                echo.write(out)
            (s["tests"].setdefault(test, {"output": [], "action": None, "time": 0.0})["output"] if test else s["output"]).append(out)
        elif action in ("pass", "fail", "skip"):
            if test:
                case = s["tests"].setdefault(test, {"output": [], "action": None, "time": 0.0})
                case["action"], case["time"] = action, ev.get("Elapsed", 0.0)
            else:
                s["action"], s["time"] = action, ev.get("Elapsed", 0.0)
        elif action == "run" and test:
            s["tests"].setdefault(test, {"output": [], "action": None, "time": 0.0})

    root = ET.Element("testsuites")
    for pkg, s in sorted(suites.items()):
        cases = s["tests"]
        # A parent test only fails because a subtest did; report the leaves
        # (and parents that have no subtests).
        leaves = {n: c for n, c in cases.items() if not any(o.startswith(n + "/") for o in cases)}
        suite = ET.SubElement(root, "testsuite", name=pkg, time=f"{s['time']:.3f}")
        counts = {"tests": 0, "failures": 0, "skipped": 0, "errors": 0}
        for name, c in sorted(leaves.items()):
            counts["tests"] += 1
            tc = ET.SubElement(suite, "testcase", classname=pkg, name=name, time=f"{c['time']:.3f}")
            text = "".join(c["output"])
            if c["action"] == "fail":
                counts["failures"] += 1
                msg = next((ln.strip() for ln in c["output"] if ln.strip() and not ln.lstrip().startswith(("=== ", "--- "))), "failed")
                ET.SubElement(tc, "failure", message=msg[:500]).text = text
            elif c["action"] == "skip":
                counts["skipped"] += 1
                ET.SubElement(tc, "skipped")
            elif c["action"] is None:  # the binary died (panic, timeout) mid-test
                counts["errors"] += 1
                ET.SubElement(tc, "error", message="test did not finish").text = text + "".join(s["output"])
        if s["action"] == "fail" and not any(c["action"] == "fail" for c in leaves.values()) and not counts["errors"]:
            # Build failure, TestMain failure or a panic outside a test.
            counts["tests"] += 1
            counts["errors"] += 1
            tc = ET.SubElement(suite, "testcase", classname=pkg, name="(package)")
            ET.SubElement(tc, "error", message="package failed").text = "".join(s["output"])
        for k, v in counts.items():
            suite.set(k, str(v))
    ET.indent(root)
    return ET.ElementTree(root)


if __name__ == "__main__":
    if len(sys.argv) != 2:
        sys.exit(__doc__)
    convert(sys.stdin, echo=sys.stdout).write(sys.argv[1], encoding="unicode", xml_declaration=True)
