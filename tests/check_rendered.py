"""Parses every rendered template (YAML or TOML) and runs a few sanity checks."""
import glob
import json
import os
import sys

import tomllib
import yaml

out = sys.argv[1]
bad = 0
docs_seen = 0
for path in sorted(glob.glob(os.path.join(out, "*"))):
    if os.path.isdir(path):
        continue
    name = os.path.basename(path)
    with open(path) as f:
        text = f.read()
    try:
        if name.endswith(".toml"):
            tomllib.loads(text)
        elif name.endswith((".yaml", ".yml")):
            for d in yaml.safe_load_all(text):
                if d is None:
                    continue
                docs_seen += 1
                if not ({"kind", "version", "runtime-endpoint"} & set(d)):
                    raise ValueError("document without kind")
                if d.get("kind") == "ConfigMap" and "template.json" in d.get("data", {}):
                    json.loads(d["data"]["template.json"])
                if d.get("kind") == "Secret" and "config.yaml" in d.get("stringData", {}):
                    cfg = yaml.safe_load(d["stringData"]["config.yaml"])
                    assert cfg["issuer"].startswith("https://"), "dex issuer"
        print(f"ok   {name}")
    except Exception as e:  # noqa: BLE001
        bad += 1
        print(f"FAIL {name}: {e}")
print(f"{docs_seen} Kubernetes documents")
sys.exit(1 if bad else 0)
