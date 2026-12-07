#!/usr/bin/env python3
"""Read-only Tendril MCP stdio doctor, using only the Python standard library.

Keep the client configuration in a protected local file. This script never reads
or prints its contents. It calls only initialize, tools/list and the devices
tool, then closes the same MCP process. Online inventory is not an execution
test or an authorization grant. No jobs or remote file operations are created.

The exchange timeout is a total deadline (default 20 seconds, maximum 120).
Shutdown adds at most three seconds. Raw server output is never printed.
"""

import argparse
from collections import Counter
import json
import math
from pathlib import Path
import queue
import re
import subprocess
import sys
import threading
import time


PROTOCOL_VERSION = "2025-11-25"
SUPPORTED_VERSIONS = {"2024-11-05", "2025-03-26", "2025-06-18", PROTOCOL_VERSION}
MAX_LINE = 4 * 1024 * 1024
MAX_STDOUT = 8 * 1024 * 1024
MAX_STDERR = 64 * 1024
SAFE_LABEL = re.compile(r"[A-Za-z0-9][A-Za-z0-9._+/-]{0,127}\Z")


class CheckError(Exception):
    """Only static, non-sensitive messages may be supplied here."""


def label(value):
    if not isinstance(value, str) or not SAFE_LABEL.fullmatch(value):
        raise CheckError("Invalid server version or tool-name metadata")
    return value


def object_value(value, description):
    if not isinstance(value, dict):
        raise CheckError(description + " must be a non-null JSON object")
    return value


def strict_object(pairs):
    result = {}
    for key, value in pairs:
        if key in result:
            raise ValueError("duplicate JSON key")
        result[key] = value
    return result


def reject_constant(_):
    raise ValueError("invalid JSON constant")


def parse_json(data):
    try:
        if isinstance(data, bytes):
            data = data.decode("utf-8")
        return json.loads(data, object_pairs_hook=strict_object,
                          parse_constant=reject_constant)
    except (ValueError, UnicodeError, RecursionError):
        raise CheckError("Server returned invalid JSON") from None


class MCP:
    def __init__(self, binary, config, timeout):
        self.deadline = time.monotonic() + timeout
        self.sequence = 0
        self.messages = queue.Queue(maxsize=4)
        self.problem = None
        self.writer = None
        try:
            self.process = subprocess.Popen(
                [binary, "-config", config], stdin=subprocess.PIPE,
                stdout=subprocess.PIPE, stderr=subprocess.PIPE, bufsize=0,
                shell=False,
                creationflags=subprocess.CREATE_NO_WINDOW if sys.platform == "win32" else 0,
            )
        except OSError:
            raise CheckError("Could not start the MCP executable") from None
        threading.Thread(target=self._read_stdout, daemon=True).start()
        threading.Thread(target=self._drain_stderr, daemon=True).start()

    def _post(self, value):
        try:
            self.messages.put_nowait(value)
        except queue.Full:
            self.problem = "Server exceeded the bounded response queue"

    def _read_stdout(self):
        total = 0
        try:
            while True:
                line = self.process.stdout.readline(MAX_LINE + 1)
                if not line:
                    self._post(None)
                    return
                total += len(line)
                if len(line) > MAX_LINE or total > MAX_STDOUT:
                    self.problem = "Server exceeded the bounded stdout limit"
                    return
                if not line.endswith(b"\n"):
                    self.problem = "Server returned an incomplete stdio message"
                    return
                self._post(line)
                if self.problem:
                    return
        except (OSError, ValueError):
            self.problem = "MCP stdout became unavailable"

    def _drain_stderr(self):
        # Drain without storing logs, which may contain paths or credentials.
        total = 0
        try:
            while True:
                block = self.process.stderr.read(4096)
                if not block:
                    return
                total += len(block)
                if total > MAX_STDERR:
                    self.problem = "Server exceeded the bounded stderr limit"
                    return
        except (OSError, ValueError):
            return

    def remaining(self):
        if self.problem:
            raise CheckError(self.problem)
        remaining = self.deadline - time.monotonic()
        if remaining <= 0:
            raise CheckError("MCP exchange exceeded its total timeout")
        return remaining

    def send(self, message):
        data = json.dumps(message, ensure_ascii=True, separators=(",", ":")).encode() + b"\n"
        done = threading.Event()
        failed = []

        def write():
            try:
                view = memoryview(data)
                while view:
                    written = self.process.stdin.write(view)
                    if not written:
                        raise OSError("closed stdin")
                    view = view[written:]
            except (OSError, ValueError):
                failed.append(True)
            finally:
                done.set()

        self.writer = threading.Thread(target=write, daemon=True)
        self.writer.start()
        if not done.wait(self.remaining()):
            raise CheckError("MCP stdin write exceeded the total timeout")
        if failed:
            raise CheckError("MCP disconnected while receiving a request")

    def call(self, method, params):
        self.sequence += 1
        request_id = self.sequence
        self.send({"jsonrpc": "2.0", "id": request_id, "method": method, "params": params})
        notifications = 0
        while True:
            try:
                line = self.messages.get(timeout=min(self.remaining(), 0.1))
            except queue.Empty:
                continue
            if line is None:
                raise CheckError("MCP disconnected before returning a response")
            reply = object_value(parse_json(line), "JSON-RPC message")
            if reply.get("jsonrpc") != "2.0":
                raise CheckError("Invalid JSON-RPC version")
            if "id" not in reply:
                if not isinstance(reply.get("method"), str) or "result" in reply or "error" in reply:
                    raise CheckError("Malformed JSON-RPC notification")
                if "params" in reply and not isinstance(reply["params"], dict):
                    raise CheckError("Malformed JSON-RPC notification parameters")
                notifications += 1
                if notifications > 32:
                    raise CheckError("Server exceeded the notification limit")
                continue
            if type(reply["id"]) is not int or reply["id"] != request_id or "method" in reply:
                raise CheckError("Unexpected JSON-RPC response identity")
            if "error" in reply:
                raise CheckError("MCP returned a protocol error; server details suppressed")
            return object_value(reply.get("result"), "JSON-RPC result")

    def close(self):
        # A timed-out writer can still own a pipe write: stop the process first
        # in that case rather than blocking while closing its stdin.
        forced = self.writer is not None and self.writer.is_alive()
        if forced and self.process.poll() is None:
            self.process.terminate()
        else:
            try:
                self.process.stdin.close()
            except (OSError, ValueError):
                pass
        for action in (None, self.process.terminate, self.process.kill):
            if action is not None and self.process.poll() is None:
                forced = True
                action()
            try:
                code = self.process.wait(timeout=1)
                if forced:
                    raise CheckError("MCP required forced shutdown after the exchange")
                if code != 0:
                    raise CheckError("MCP process exited unsuccessfully")
                return
            except subprocess.TimeoutExpired:
                continue
        raise CheckError("MCP did not stop within the shutdown deadline")


def discover(client):
    names = []
    cursors = set()
    params = {}
    for _ in range(8):
        result = client.call("tools/list", params)
        tools = result.get("tools")
        if not isinstance(tools, list):
            raise CheckError("Tool discovery returned a non-array or null tools field")
        for tool in tools:
            tool = object_value(tool, "Tool definition")
            name = label(tool.get("name"))
            object_value(tool.get("inputSchema"), "Tool input schema")
            if name in names:
                raise CheckError("Tool discovery returned duplicate names")
            names.append(name)
            if len(names) > 256:
                raise CheckError("Tool discovery exceeded the tool limit")
        if "nextCursor" not in result:
            if "devices" not in names:
                raise CheckError("The required devices tool was not advertised")
            return sorted(names)
        cursor = result["nextCursor"]
        if not isinstance(cursor, str) or not cursor or len(cursor) > 1024 or cursor in cursors:
            raise CheckError("Invalid tool-discovery pagination cursor")
        cursors.add(cursor)
        params = {"cursor": cursor}
    raise CheckError("Tool discovery exceeded the page limit")


def inventory(result):
    if "isError" in result and type(result["isError"]) is not bool:
        raise CheckError("devices returned an invalid isError field")
    if result.get("isError"):
        raise CheckError("devices reported an error; server details suppressed")
    content = result.get("content")
    if not isinstance(content, list) or len(content) > 32:
        raise CheckError("devices returned an invalid content field")
    if any(not isinstance(block, dict) or block.get("type") != "text" or
           not isinstance(block.get("text"), str) for block in content):
        raise CheckError("devices returned malformed or unsupported content blocks")
    if "structuredContent" in result:
        value = object_value(result["structuredContent"], "devices structured content")
    else:
        if len(content) != 1 or not isinstance(content[0], dict) or content[0].get("type") != "text" or not isinstance(content[0].get("text"), str):
            raise CheckError("devices did not return structured or JSON text content")
        value = object_value(parse_json(content[0]["text"]), "devices text content")
    devices = value.get("devices")
    if not isinstance(devices, list) or len(devices) > 10000:
        raise CheckError("devices returned a null, non-array or oversized inventory")
    counts = Counter(total=len(devices), online=0, offline=0, revoked=0, online_unrevoked=0)
    routes = {}
    seen = set()
    for device in devices:
        device = object_value(device, "Device inventory entry")
        identifier, route, profile = (device.get(k) for k in ("device_id", "route", "profile"))
        if any(not isinstance(v, str) or not v or len(v) > 256 for v in (identifier, route, profile)):
            raise CheckError("Device inventory entry has missing or invalid routing fields")
        if type(device.get("online")) is not bool or type(device.get("revoked", False)) is not bool:
            raise CheckError("Device inventory entry has invalid readiness fields")
        if (identifier, route) in seen:
            raise CheckError("Device inventory contains a duplicate route")
        seen.add((identifier, route))
        # Never render arbitrary route labels, identifiers, names or identities.
        bucket = route if route in {"native", "termux", "adb"} else "other"
        per_route = routes.setdefault(bucket, Counter(total=0, online=0, offline=0))
        per_route["total"] += 1
        state = "online" if device["online"] else "offline"
        counts[state] += 1
        per_route[state] += 1
        counts["revoked"] += int(device.get("revoked", False))
        counts["online_unrevoked"] += int(device["online"] and not device.get("revoked", False))
    return {**counts, "by_route": dict(sorted(routes.items()))}


def absolute_file(value):
    path = Path(value)
    try:
        valid = path.is_absolute() and path.is_file()
    except OSError:
        valid = False
    if not valid:
        raise argparse.ArgumentTypeError("an absolute existing file is required")
    return str(path)


def bounded_timeout(value):
    try:
        seconds = float(value)
    except ValueError:
        raise argparse.ArgumentTypeError("timeout must be a number from 1 to 120") from None
    if not math.isfinite(seconds) or not 1 <= seconds <= 120:
        raise argparse.ArgumentTypeError("timeout must be a number from 1 to 120")
    return seconds


def absolute_executable(value):
    path = absolute_file(value)
    # Windows can route .cmd/.bat files through a command interpreter even
    # with shell=False. The doctor accepts only the native MCP executable.
    if sys.platform == "win32" and Path(path).suffix.lower() != ".exe":
        raise argparse.ArgumentTypeError("Windows --mcp must name a native .exe file")
    return path


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--mcp", required=True, type=absolute_executable, help="absolute Tendril MCP executable path")
    parser.add_argument("--config", required=True, type=absolute_file, help="absolute protected client configuration path")
    parser.add_argument("--timeout", type=bounded_timeout, default=20.0, help="total exchange timeout in seconds (1–120, default 20)")
    args = parser.parse_args()
    client = None
    stage = "start"
    failure = None
    report = None
    try:
        client = MCP(args.mcp, args.config, args.timeout)
        stage = "initialize"
        initialized = client.call("initialize", {"protocolVersion": PROTOCOL_VERSION, "capabilities": {}, "clientInfo": {"name": "tendril-integration-doctor", "version": "1"}})
        version = initialized.get("protocolVersion")
        if not isinstance(version, str) or version not in SUPPORTED_VERSIONS:
            raise CheckError("Unsupported or missing negotiated MCP protocol version")
        server = object_value(initialized.get("serverInfo"), "Server information")
        server_info = {"name": label(server.get("name")), "version": label(server.get("version"))}
        capabilities = object_value(initialized.get("capabilities"), "Server capabilities")
        object_value(capabilities.get("tools"), "Server tools capability")
        client.send({"jsonrpc": "2.0", "method": "notifications/initialized"})
        stage = "tools/list"
        names = discover(client)
        stage = "devices"
        routes = inventory(client.call("tools/call", {"name": "devices", "arguments": {}}))
        client.remaining()
        report = {"ok": True, "read_only": True, "protocol_version": version, "server": server_info,
                  "tools": {"count": len(names), "names": names}, "routes": routes,
                  "readiness": {"mcp": True, "broker_inventory": True, "online_routes_available": routes["online_unrevoked"] > 0}}
    except CheckError as error:
        failure = {"ok": False, "stage": stage, "error": str(error)}
    except (OSError, ValueError, TypeError, KeyError):
        failure = {"ok": False, "stage": stage, "error": "Integration check failed; local/server details suppressed"}
    finally:
        if client is not None:
            try:
                client.close()
            except (CheckError, OSError) as error:
                if failure is None:
                    message = str(error) if isinstance(error, CheckError) else "MCP shutdown failed"
                    failure = {"ok": False, "stage": "shutdown", "error": message}
    print(json.dumps(failure or report, ensure_ascii=True, indent=2))
    return 1 if failure else 0


if __name__ == "__main__":
    sys.exit(main())
