"""Independent Python MCP SDK acceptance against an explicitly disposable fixture.

Requires mcp==2.3.0. This exercises real Windows execution, NOT an installed fleet.
The fixture manifest is produced by mcp-integration-drill.ps1. Credentials are
read from its private token file, never printed or passed on the command line.
"""
import argparse
import asyncio
from contextlib import asynccontextmanager
import importlib.metadata
import json
import logging
from pathlib import Path
import traceback
import tomllib
import uuid

import httpx2
from mcp import Client, StdioServerParameters
from mcp.client.streamable_http import streamable_http_client

logging.basicConfig(level=logging.CRITICAL)
TERMINAL = {"succeeded", "failed", "cancelled", "timed_out", "expired", "outcome_unknown"}


def data(result):
    value = result.structured_content
    text = json.loads(next(c.text for c in result.content if c.type == "text"))
    assert value == text, "structured result and text fallback differ"
    return value


@asynccontextmanager
async def connect(f, transport, mode):
    if transport == "stdio":
        params = StdioServerParameters(command=f["mcp"], args=["-config", f["config"]])
        async with Client(params, mode=mode, read_timeout_seconds=45) as client:
            yield client
    else:
        token = Path(f["http_token_file"]).read_text(encoding="utf-8").strip()
        async with httpx2.AsyncClient(headers={"Authorization": "Bearer " + token}, timeout=45, trust_env=False) as http:
            async with Client(streamable_http_client(f["http_url"], http_client=http), mode=mode, read_timeout_seconds=45) as client:
                yield client


async def finish(client, result):
    v = data(result)
    async with asyncio.timeout(40):
        while v["state"] not in TERMINAL:
            await asyncio.sleep(0.25)
            v = data(await client.call_tool("job", {"job_id": v["job_id"]}))
    assert v["state"] == "succeeded", "fixture job failed"
    return v


async def run(f, transport, mode):
    assert f.get("disposable_mcp_fixture") is True, "disposable fixture manifest required"
    root = Path(f["scratch"]).resolve(strict=True)
    suffix = uuid.uuid4().hex
    target = {"device_id": f["device_id"], "route": "native", "profile": "operator"}
    marker = str(root / (suffix + ".txt"))
    script_path = str(root / (suffix + ".ps1"))
    ledger = str(root / (suffix + ".ledger"))
    # The script runs only on the same disposable local Windows endpoint whose
    # identity/home we verify below. Arguments remain separate literal argv.
    script = """param([string]$Marker,[string]$Ledger)
$ErrorActionPreference='Stop'
[IO.File]::AppendAllText($Ledger,"start`n")
Start-Sleep -Seconds 12
[IO.File]::AppendAllText($Marker,"persisted by native process`n")
[IO.File]::AppendAllText($Ledger,"end`n")
[Console]::WriteLine('fixture finished')
"""
    payload = "MCP fixture: café Ω\n" + ("bounded output\n" * 400)
    async with connect(f, transport, mode) as client:
        negotiated = client.protocol_version
        assert negotiated == ("2026-07-28" if mode == "auto" else "2025-11-25")
        assert client.instructions and "request_id" in client.instructions
        catalog = await client.list_tools()
        tools = {tool.name: tool for tool in catalog.tools}
        required = {"devices", "exec", "files_write", "files_read", "files_list", "files_stat", "job", "cancel", "transfer_upload", "transfer_download", "transfer_status", "session_status"}
        assert required <= tools.keys(), "missing expected source tool"
        assert tools["devices"].annotations.read_only_hint
        assert not tools["exec"].annotations.read_only_hint
        devices = data(await client.call_tool("devices", {}))["devices"]
        device = next(d for d in devices if d["device_id"] == f["device_id"] and d["route"] == "native")
        assert device["online"] and device["profile"] == "operator"
        assert Path(device["identity"]["home"]).resolve() == root, "fixture identity mismatch"
        write_args = target | {"request_id": suffix+"-write", "path": marker, "mode": "create", "content": payload}
        first = await finish(client, await client.call_tool("files_write", write_args))
        again = await finish(client, await client.call_tool("files_write", write_args))
        assert first["job_id"] == again["job_id"], "identical submission duplicated a job"
        conflict = await client.call_tool("files_write", target | {"request_id": suffix+"-conflict", "path": marker, "mode": "create", "content": "must not overwrite"})
        assert conflict.is_error and data(conflict)["job_id"], "failed operation lacks error/recovery handle"
        assert Path(marker).read_text(encoding="utf-8") == payload, "create-only changed existing file"
        await finish(client, await client.call_tool("files_write", target | {"request_id": suffix+"-script", "path": script_path, "mode": "create", "content": script}))
        execution = target | {"request_id": suffix+"-exec", "executable": f["powershell"], "args": ["-NoProfile", "-NonInteractive", "-ExecutionPolicy", "RemoteSigned", "-File", script_path, "-Marker", marker, "-Ledger", ledger], "timeout_ms": 30000}
        initial = data(await client.call_tool("exec", execution))
        assert initial["state"] not in TERMINAL, "did not observe an in-flight job before disconnect"
        job_id = initial["job_id"]
    # Close the actual MCP transport/server, then recover from a fresh client.
    async with connect(f, transport, mode) as client:
        final = await finish(client, await client.call_tool("job", {"job_id": job_id}))
        assert final["exit_code"] == 0
        repeated = await finish(client, await client.call_tool("exec", execution))
        assert repeated["job_id"] == job_id
        assert Path(ledger).read_text().splitlines() == ["start", "end"], "execution replayed"
        read = await finish(client, await client.call_tool("files_read", target | {"path": marker}))
        content = read["content"]
        while read.get("next_offset") is not None:
            read = data(await client.call_tool("job", {"job_id": read["job_id"], "offset": read["next_offset"]}))
            content += read["content"]
        expected = payload + "persisted by native process\n"
        assert content == expected == Path(marker).read_text(encoding="utf-8"), "persisted readback differs"
        for tool in ("files_stat", "files_list"):
            await finish(client, await client.call_tool(tool, target | {"path": marker if tool == "files_stat" else str(root)}))
        upload_source = root / (suffix + ".upload")
        remote = root / (suffix + ".remote")
        download = root / (suffix + ".download")
        blob = bytes(range(256)) * 1200
        upload_source.write_bytes(blob)
        uploaded = await client.call_tool("transfer_upload", target | {"request_id": suffix+"-up", "local_path": str(upload_source), "remote_path": str(remote), "mode": "create"})
        assert not uploaded.is_error and data(uploaded)["state"] == "succeeded"
        downloaded = await client.call_tool("transfer_download", target | {"request_id": suffix+"-down", "local_path": str(download), "remote_path": str(remote)})
        assert not downloaded.is_error and data(downloaded)["state"] == "succeeded"
        assert download.read_bytes() == remote.read_bytes() == blob
        for tool in ("session_status", "transfer_status"):
            assert not (await client.call_tool(tool, {})).is_error
        # Only this run's explicitly created files, after terminal completion.
        for path in (marker, script_path, ledger, upload_source, remote, download):
            Path(path).unlink()
    return {"transport": transport, "protocol": negotiated, "sdk": importlib.metadata.version("mcp"), "observed": ["discovery", "create-conflict", "request-deduplication", "in-flight-disconnect-recovery", "single-invocation-ledger", "paged-persisted-readback", "binary-transfer-roundtrip", "status-tools"]}


async def main(args):
    f = json.loads(Path(args.fixture).read_text(encoding="utf-8-sig"))
    bundle = Path(args.fixture).parent / "bundle"
    manifest = json.loads((bundle / "connection.json").read_text())
    codex = tomllib.loads((bundle / "codex.toml").read_text())["mcp_servers"]["tendril"]
    openclaw = json.loads((bundle / "openclaw.json").read_text())["mcp"]["servers"]["tendril"]
    vscode = json.loads((bundle / "vscode-mcp.json").read_text())["servers"]["tendril"]
    generic = json.loads((bundle / "mcp-servers.json").read_text())["mcpServers"]["tendril"]
    for snippet in (manifest["server"], codex, openclaw, vscode, generic):
        assert snippet["command"] == f["mcp"] and snippet["args"] == ["-config", f["config"]]
    async with asyncio.timeout(180):
        result = await run(f, args.transport, args.mode)
    print(json.dumps(result))


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--fixture", required=True)
    parser.add_argument("--transport", choices=["stdio", "http"], required=True)
    parser.add_argument("--mode", choices=["auto", "legacy"], default="auto")
    args = parser.parse_args()
    try:
        asyncio.run(main(args))
    except Exception as exc:
        # Raw SDK exceptions may contain local paths or request content. Private
        # fixture logs can be inspected separately when a check fails.
        Path(args.fixture).with_name("acceptance-error.log").write_text(traceback.format_exc(), encoding="utf-8")
        print(json.dumps({"failed": True, "error_type": type(exc).__name__, "reason": str(exc) if isinstance(exc, AssertionError) else "SDK acceptance failed; inspect private acceptance-error.log"}))
        raise SystemExit(1)
