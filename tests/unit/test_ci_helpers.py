"""The CI helper scripts (tests/go_coverage.py, tests/junit_summary.py)."""
import importlib.util

from conftest import REPO


def load(name):
    spec = importlib.util.spec_from_file_location(name, REPO / "tests" / f"{name}.py")
    mod = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(mod)
    return mod


go_coverage = load("go_coverage")
junit_summary = load("junit_summary")

M = go_coverage.MODULE
PROFILE = [
    "mode: atomic",
    f"{M}internal/kube/client.go:10.1,12.2 3 1",
    f"{M}internal/kube/client.go:14.1,15.2 1 0",
    f"{M}internal/kube/client.go:14.1,15.2 1 4",  # same block from another test binary
    f"{M}internal/pve/client.go:1.1,2.2 4 0",
    f"{M}cmd/sk8s-console/main.go:1.1,2.2 5 0",
    "",
]


def test_parse_counts_each_block_once():
    pkgs = go_coverage.parse(PROFILE)
    assert pkgs == {"internal/kube": [4, 4], "internal/pve": [0, 4], "cmd/sk8s-console": [0, 5]}


def test_report_floors():
    pkgs = go_coverage.parse(PROFILE)
    md, failures = go_coverage.report(pkgs, floors={"internal/kube": 90, "internal/pve": 10, "internal/new": 5}, exempt={"cmd/sk8s-console"})
    assert "| `internal/kube` | 100.0% | 4/4 | ok (floor 90%) |" in md
    assert "| **total** | **30.8%** | 4/13 | |" in md
    assert failures == ["internal/new: 0.0% < floor 5%", "internal/pve: 0.0% < floor 10%"]


def test_package_without_floor_needs_some_tests():
    _, failures = go_coverage.report({"internal/new": [0, 10], "internal/other": [1, 10]}, floors={}, exempt=set())
    assert failures == ["internal/new: 10 statements and no test covers any of them"]


def test_main_writes_summary_and_exit_code(tmp_path, capsys):
    prof = tmp_path / "c.out"
    prof.write_text("\n".join(PROFILE))
    summary = tmp_path / "summary.md"
    rc = go_coverage.main([str(prof), "--summary", str(summary)])
    assert rc == 1  # the real floors fail on this tiny profile
    assert "Go unit test coverage" in summary.read_text()
    assert "::error title=Go coverage::" in capsys.readouterr().out


def test_floors_cover_every_internal_package():
    internal = {p.parent.relative_to(REPO).as_posix() for p in (REPO / "internal").glob("*/*.go") if not p.name.endswith("_test.go")}
    assert internal <= set(go_coverage.FLOORS), f"add a floor for {internal - set(go_coverage.FLOORS)}"


def test_junit_summary(tmp_path):
    xml = tmp_path / "r.xml"
    xml.write_text("""<testsuites><testsuite>
      <testcase classname="a" name="ok"/>
      <testcase classname="a" name="bad"><failure message="expected 1 | got 2">trace</failure></testcase>
      <testcase classname="b" name="boom"><error>line1
line2</error></testcase>
      <testcase classname="b" name="later"><skipped/></testcase>
    </testsuite></testsuites>""")
    md = junit_summary.summarize("UI", [str(xml), str(tmp_path / "missing.xml")])
    assert md.startswith("### ❌ UI")
    assert "4 tests: 1 passed, 1 failed, 1 errors, 1 skipped" in md
    assert "| `a bad` | failure | expected 1 \\| got 2 |" in md
    assert "| `b boom` | error | line1 / line2 |" in md
    assert "could not read report" in md


def test_junit_summary_all_green(tmp_path):
    xml = tmp_path / "r.xml"
    xml.write_text('<testsuite><testcase classname="a" name="ok"/></testsuite>')
    assert junit_summary.summarize("Go", [str(xml)]).startswith("### ✅ Go")


gojson_junit = load("gojson_junit")


def events(*evs):
    import json
    return [json.dumps(e) + "\n" for e in evs]


def test_gojson_junit_reports_leaves_and_failures(tmp_path):
    P = "example.com/p"
    lines = events(
        {"Action": "run", "Package": P, "Test": "TestA"},
        {"Action": "output", "Package": P, "Test": "TestA", "Output": "=== RUN   TestA\n"},
        {"Action": "pass", "Package": P, "Test": "TestA", "Elapsed": 0.01},
        {"Action": "run", "Package": P, "Test": "TestB"},
        {"Action": "run", "Package": P, "Test": "TestB/sub_ok"},
        {"Action": "pass", "Package": P, "Test": "TestB/sub_ok"},
        {"Action": "run", "Package": P, "Test": "TestB/sub_bad"},
        {"Action": "output", "Package": P, "Test": "TestB/sub_bad", "Output": "    b_test.go:9: got 2, want 1\n"},
        {"Action": "fail", "Package": P, "Test": "TestB/sub_bad"},
        {"Action": "fail", "Package": P, "Test": "TestB"},
        {"Action": "run", "Package": P, "Test": "TestC"},
        {"Action": "skip", "Package": P, "Test": "TestC"},
        {"Action": "fail", "Package": P, "Elapsed": 1.5},
    ) + ["not json: build output\n"]
    tree = gojson_junit.convert(lines)
    suite = tree.getroot().find("testsuite")
    assert suite.get("tests") == "4" and suite.get("failures") == "1" and suite.get("skipped") == "1"
    names = [c.get("name") for c in suite.iter("testcase")]
    assert names == ["TestA", "TestB/sub_bad", "TestB/sub_ok", "TestC"]  # TestB itself is not a leaf
    fail = suite.find("testcase[@name='TestB/sub_bad']/failure")
    assert fail.get("message") == "b_test.go:9: got 2, want 1"
    out = tmp_path / "r.xml"
    tree.write(out, encoding="unicode", xml_declaration=True)
    assert "4 tests: 2 passed, 1 failed, 0 errors, 1 skipped" in junit_summary.summarize("Go", [str(out)])


def test_gojson_junit_package_level_failure():
    P = "example.com/broken"
    lines = events(
        {"Action": "output", "Package": P, "Output": "panic: boom in init\n"},
        {"Action": "fail", "Package": P},
    )
    suite = gojson_junit.convert(lines).getroot().find("testsuite")
    assert suite.get("errors") == "1"
    assert "panic: boom" in suite.find("testcase[@name='(package)']/error").text


def test_gojson_junit_unfinished_test_is_an_error():
    P = "example.com/hang"
    lines = events(
        {"Action": "run", "Package": P, "Test": "TestSlow"},
        {"Action": "output", "Package": P, "Output": "panic: test timed out after 10m\n"},
        {"Action": "fail", "Package": P},
    )
    suite = gojson_junit.convert(lines).getroot().find("testsuite")
    assert suite.get("errors") == "1"
    assert "timed out" in suite.find("testcase[@name='TestSlow']/error").text
