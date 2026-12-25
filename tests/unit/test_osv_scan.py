"""tools/osv_scan.py: asks about the right packages, keeps fixable findings."""
import importlib.util
import pathlib

spec = importlib.util.spec_from_file_location("osv_scan", pathlib.Path(__file__).resolve().parents[2] / "tools/osv_scan.py")
osv = importlib.util.module_from_spec(spec)
spec.loader.exec_module(osv)


def test_scan_keeps_only_fixable():
    sboms = {"images/app.cdx.json": {"components": [
        {"name": "libssl3", "version": "3.0-1+b1", "purl": "pkg:deb/debian/libssl3@3.0-1%2Bb1",
         "properties": [{"name": "sk8s:source", "value": "openssl"}, {"name": "sk8s:source-version", "value": "3.0-1"}]},
        {"name": "stdlib", "version": "1.27.0", "purl": "pkg:golang/stdlib@1.27.0"},
    ]}}
    asked = []

    def fetch(url, body=None):
        if body:
            asked.extend(body["queries"])
            return {"results": [{"vulns": [{"id": "DEB-1"}]}, {"vulns": [{"id": "GO-1"}]}]}
        eco, name, events = {"DEB-1": ("Debian:13", "openssl", [{"introduced": "0"}]),
                             "GO-1": ("Go", "stdlib", [{"introduced": "0"}, {"fixed": "1.27.1"}])}[url.rsplit("/", 1)[1]]
        return {"affected": [{"package": {"ecosystem": eco, "name": name}, "ranges": [{"events": events}]}]}

    found = osv.scan(sboms, "13", fetch)
    assert asked[0] == {"package": {"ecosystem": "Debian:13", "name": "openssl"}, "version": "3.0-1"}
    assert found == [("Go", "stdlib", "1.27.0", "GO-1", ["1.27.1"], ["app"])]
    assert "GO-1" in osv.report(found)
