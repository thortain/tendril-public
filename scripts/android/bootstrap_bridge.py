"""Temporary, loopback-only file bridge for an explicitly selected USB device.

Use adb reverse tcp:18765 tcp:18765, then invoke curl inside Termux.
Only named files in the JSON manifest can be downloaded. Reports are bounded,
stored locally, and never printed. Stop the server and remove adb reverse once
provisioning is complete. This is an installation helper, not a runtime API.
"""
import argparse
import json
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from pathlib import Path


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("--manifest", required=True, type=Path)
    parser.add_argument("--reports", required=True, type=Path)
    parser.add_argument("--port", type=int, default=18765)
    args = parser.parse_args()
    args.reports.mkdir(parents=True, exist_ok=True)

    class Handler(BaseHTTPRequestHandler):
        def log_message(self, *_):
            pass

        def do_GET(self):
            # Read afresh so a newly built artifact can be staged deliberately.
            manifest = json.loads(args.manifest.read_text(encoding="utf-8-sig"))
            path = manifest.get(self.path)
            if not path:
                self.send_error(404)
                return
            file = Path(path)
            if not file.is_file():
                self.send_error(404)
                return
            self.send_response(200)
            self.send_header("Content-Type", "application/octet-stream")
            self.send_header("Content-Length", str(file.stat().st_size))
            self.end_headers()
            with file.open("rb") as stream:
                while chunk := stream.read(65536):
                    self.wfile.write(chunk)

        def do_POST(self):
            name = self.path.removeprefix("/report/")
            if self.path != "/report/" + name or not name or any(
                c not in "abcdefghijklmnopqrstuvwxyz0123456789-_" for c in name
            ):
                self.send_error(404)
                return
            try:
                size = int(self.headers.get("Content-Length", "0"))
            except ValueError:
                self.send_error(400)
                return
            if not 0 < size <= 1024 * 1024:
                self.send_error(413)
                return
            (args.reports / (name + ".txt")).write_bytes(self.rfile.read(size))
            self.send_response(204)
            self.end_headers()

    ThreadingHTTPServer(("127.0.0.1", args.port), Handler).serve_forever()


if __name__ == "__main__":
    main()
