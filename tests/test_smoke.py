"""scripts/smoke.sh: the platform box's after-update check, against a stub.

The stub is a tiny HTTP server whose answers each test sets. Bash, curl and
a POSIX system are needed, so this skips on Windows like the other bash tests.
"""
import http.server
import pathlib
import subprocess
import threading
import unittest

from shellstub import ON_WINDOWS, ROOT

GOOD = {
    "/readyz": (200, "ok"),
    "/metrics": (200, 'platform_build_info{version="0.1.0",commit="abc"} 1\n'
                      'platform_part_up{part="docker"} 1\n'
                      'platform_part_up{part="glitchtip"} 1\n'),
    "/login": (200, "<html><title>Log in · platform</title></html>"),
    "/_health/": (200, "ok"),
}


class Stub:
    def __init__(self, routes):
        routes = dict(routes)

        class H(http.server.BaseHTTPRequestHandler):
            def do_GET(self):
                code, body = routes.get(self.path, (404, "not found"))
                data = body.encode()
                self.send_response(code)
                self.send_header("Content-Length", str(len(data)))
                self.end_headers()
                self.wfile.write(data)

            def log_message(self, *a):
                pass

        self.srv = http.server.ThreadingHTTPServer(("127.0.0.1", 0), H)
        self.url = f"http://127.0.0.1:{self.srv.server_address[1]}"
        threading.Thread(target=self.srv.serve_forever, daemon=True).start()

    def close(self):
        self.srv.shutdown()
        self.srv.server_close()


def smoke(*args, wait="3"):
    return subprocess.run(
        ["bash", str(ROOT / "scripts/smoke.sh"), *args],
        capture_output=True, text=True, timeout=60,
        env={"PATH": "/usr/bin:/bin", "SMOKE_WAIT": wait},
    )


@unittest.skipIf(ON_WINDOWS, "bash script, runs on Linux")
class SmokeTest(unittest.TestCase):
    def run_with(self, routes):
        s = Stub(routes)
        try:
            return smoke(s.url, s.url)
        finally:
            s.close()

    def test_all_ok(self):
        r = self.run_with(GOOD)
        self.assertEqual(r.returncode, 0, r.stdout + r.stderr)
        oks = [l for l in r.stdout.splitlines() if l.startswith("ok ")]
        self.assertEqual(len(oks), 5, r.stdout)
        self.assertIn("smoke: 5 ok, 0 failed", r.stdout)

    def test_marker_missing(self):
        r = self.run_with({**GOOD, "/login": (200, "<title>Error</title>")})
        self.assertEqual(r.returncode, 1)
        self.assertIn("FAIL main-page", r.stdout)

    def test_part_down(self):
        bad = GOOD["/metrics"][1].replace('part="glitchtip"} 1', 'part="glitchtip"} 0')
        r = self.run_with({**GOOD, "/metrics": (200, bad)})
        self.assertEqual(r.returncode, 1)
        self.assertIn("FAIL parts", r.stdout)

    def test_no_version(self):
        r = self.run_with({**GOOD, "/metrics": (200, 'platform_part_up{part="docker"} 1\n')})
        self.assertEqual(r.returncode, 1)
        self.assertIn("FAIL version", r.stdout)

    def test_health_never_up(self):
        r = smoke("http://127.0.0.1:9", "http://127.0.0.1:9")
        self.assertEqual(r.returncode, 1)
        self.assertIn("FAIL health", r.stdout)

    def test_no_args(self):
        r = smoke()
        self.assertEqual(r.returncode, 2)
        self.assertIn("usage", r.stderr)


if __name__ == "__main__":
    unittest.main()
