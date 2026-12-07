"""Call Tendril through the actual stdio MCP transport for integration checks.

The arguments and outputs may contain operational data. Keep them in protected
local files, not in source control. No enrollment token is passed to this script.
"""
import argparse
import json
import subprocess
import sys


class MCP:
    def __init__(self, binary, config):
        self.process = subprocess.Popen(
            [binary, "-config", config], stdin=subprocess.PIPE,
            stdout=subprocess.PIPE, stderr=subprocess.PIPE, text=True,
            encoding="utf-8", bufsize=1,
            creationflags=subprocess.CREATE_NO_WINDOW if sys.platform == "win32" else 0,
        )
        self.sequence = 0
        self.call("initialize", {"protocolVersion": "2025-11-25", "capabilities": {},
                                 "clientInfo": {"name": "tendril-live-check", "version": "0.1"}})
        self.send({"jsonrpc": "2.0", "method": "notifications/initialized"})

    def send(self, message):
        self.process.stdin.write(json.dumps(message, ensure_ascii=True) + "\n")
        self.process.stdin.flush()

    def call(self, method, params):
        self.sequence += 1
        request_id = self.sequence
        self.send({"jsonrpc": "2.0", "id": request_id, "method": method, "params": params})
        while True:
            line = self.process.stdout.readline()
            if not line:
                raise RuntimeError("MCP exited before replying: " + self.process.stderr.read()[:1000])
            reply = json.loads(line)
            if reply.get("id") == request_id:
                if "error" in reply:
                    raise RuntimeError(str(reply["error"]))
                return reply["result"]

    def close(self):
        self.process.stdin.close()
        try:
            self.process.wait(timeout=5)
        except subprocess.TimeoutExpired:
            self.process.terminate()
            self.process.wait(timeout=5)


def main():
    p = argparse.ArgumentParser(description=__doc__)
    p.add_argument("--binary", required=True)
    p.add_argument("--config", required=True)
    p.add_argument("--tool", default="devices")
    p.add_argument("--arguments-file")
    p.add_argument("--output")
    args = p.parse_args()
    arguments = {}
    if args.arguments_file:
        with open(args.arguments_file, encoding="utf-8-sig") as f:
            arguments = json.load(f)
    client = MCP(args.binary, args.config)
    try:
        discovered = client.call("tools/list", {})
        if args.tool not in {t["name"] for t in discovered["tools"]}:
            raise RuntimeError("Requested MCP tool was not advertised")
        result = client.call("tools/call", {"name": args.tool, "arguments": arguments})
        rendered = json.dumps(result, ensure_ascii=True, indent=2)
        if args.output:
            with open(args.output, "w", encoding="utf-8") as f:
                f.write(rendered + "\n")
        else:
            print(rendered)
        if result.get("isError"):
            sys.exit(1)
    finally:
        client.close()


if __name__ == "__main__":
    main()
