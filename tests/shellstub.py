"""Runs a repo bash script with stub commands on PATH and logs their calls.

Each stub is a small bash script: it appends its name and arguments to
log, then runs the given body (which can print canned output).
"""
import os
import pathlib
import subprocess
import tempfile

ROOT = pathlib.Path(__file__).resolve().parent.parent
ON_WINDOWS = os.name == "nt"


class Sandbox:
    def __init__(self):
        self.dir = pathlib.Path(tempfile.mkdtemp(prefix="homelab-test-"))
        self.bin = self.dir / "bin"
        self.bin.mkdir()
        self.log = self.dir / "calls.log"
        self.log.touch()

    def stub(self, name: str, body: str = "") -> None:
        path = self.bin / name
        path.write_text(
            "#!/usr/bin/env bash\n"
            f'printf "%s\\n" "{name} $*" >> "{self.log}"\n'
            f"{body}\n"
        )
        path.chmod(0o755)

    def calls(self) -> list:
        return self.log.read_text().splitlines()

    def run(self, script: str, *args: str, env: dict = None) -> subprocess.CompletedProcess:
        full_env = dict(os.environ)
        full_env.update({"PATH": f"{self.bin}:{os.environ['PATH']}", "HOMELAB_NO_PULL": "1"})
        full_env.update(env or {})
        return subprocess.run(
            ["bash", str(ROOT / script), *args],
            capture_output=True, text=True, env=full_env, timeout=60,
        )
