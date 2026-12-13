"""Shared helpers for the Python unit tests (pytest tests/unit)."""
import os
import pathlib
import subprocess
import sys

import pytest

REPO = pathlib.Path(__file__).resolve().parents[2]


@pytest.fixture
def run():
    """Run a repo script with the current Python in cwd; returns CompletedProcess."""

    def _run(script, *args, cwd=None, env=None):
        full_env = {k: v for k, v in os.environ.items() if not k.startswith(("SK8S_", "GITHUB_", "EXPECT_"))}
        full_env.update(env or {})
        return subprocess.run(
            [sys.executable, str(REPO / script), *map(str, args)],
            cwd=cwd or REPO, env=full_env, capture_output=True, text=True, check=False,
        )

    return _run
