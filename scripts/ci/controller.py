#!/usr/bin/env python3
"""Relay trusted-branch Linux CI without giving the worker GitHub credentials."""
import argparse
import base64
import fcntl
import hashlib
import ipaddress
import json
import os
from pathlib import Path
import re
import shutil
import subprocess
import sys
import time
import urllib.parse
import uuid

SHA = re.compile(r"^[0-9a-f]{40}$")


def command(args, data=None, timeout=120):
    result = subprocess.run(args, input=data, text=True, encoding="utf-8", errors="replace", capture_output=True, timeout=timeout)
    if result.returncode:
        raise RuntimeError(f"{args[0]} exited {result.returncode}: {result.stderr.strip()[-1200:]}")
    return result.stdout.strip()


def gh(path, body=None):
    args = ["gh", "api", path]
    if body is not None:
        args += ["--method", "POST", "--input", "-"]
    text = command(args, None if body is None else json.dumps(body))
    return json.loads(text) if text else None


def save(path, value):
    temporary = path.with_suffix(".tmp")
    temporary.write_text(json.dumps(value, indent=2) + "\n")
    temporary.chmod(0o600)
    temporary.replace(path)


def event(kind, **fields):
    print(json.dumps({"at": time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime()), "event": kind, **fields}), flush=True)


class Controller:
    def __init__(self, config):
        self.config = config
        for key in ("source_repository", "control_repository"):
            if not re.fullmatch(r"[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+", config[key]):
                raise ValueError(f"Invalid {key}")
        for key in ("vm_host_ssh", "worker_host_key_alias", "worker_user", "vm_name"):
            if not re.fullmatch(r"[A-Za-z0-9_.-]+", config[key]):
                raise ValueError(f"Invalid {key}")
        self.root = Path(config["state_directory"]).expanduser().resolve()
        self.root.mkdir(mode=0o700, parents=True, exist_ok=True)
        self.lock = (self.root / "controller.lock").open("a")
        fcntl.flock(self.lock, fcntl.LOCK_EX | fcntl.LOCK_NB)
        self.state_path = self.root / "state.json"
        self.state = json.loads(self.state_path.read_text()) if self.state_path.exists() else {"staged": []}
        self.owner = config["control_repository"].split("/")[0]
        if gh("user")["login"].lower() != self.owner.lower():
            raise RuntimeError("The GitHub CLI is authenticated as the wrong controller owner")

    def persist(self):
        save(self.state_path, self.state)

    def worker_address(self):
        name = self.config["vm_name"]
        script = "$ErrorActionPreference='Stop';$ProgressPreference='SilentlyContinue';"
        script += f"$v=Get-VM -Name '{name}';"
        script += "@{name=$v.Name;state=$v.State.ToString();ips=@(Get-VMNetworkAdapter -VM $v | ForEach-Object {$_.IPAddresses})}|ConvertTo-Json -Compress"
        encoded = base64.b64encode(script.encode("utf-16le")).decode()
        data = json.loads(command(["ssh", "-o", "BatchMode=yes", "-o", "ConnectTimeout=10", self.config["vm_host_ssh"], "powershell", "-NoProfile", "-NonInteractive", "-EncodedCommand", encoded]))
        if data["name"].lower() != name.lower() or data["state"] != "Running":
            raise RuntimeError("The dedicated CI VM is not running")
        addresses = []
        for text in data["ips"]:
            address = ipaddress.ip_address(text)
            if address.version == 4 and any(address in ipaddress.ip_network(net) for net in ("10.0.0.0/8", "172.16.0.0/12", "192.168.0.0/16")):
                addresses.append(str(address))
        if len(set(addresses)) != 1:
            raise RuntimeError("Expected exactly one advertised private worker IPv4 address")
        return addresses[0]

    def sftp(self, address, batch):
        args = ["sftp", "-q", "-b", "-", "-o", "BatchMode=yes", "-o", "StrictHostKeyChecking=yes", "-o", "ConnectTimeout=15", "-o", "HostKeyAlias=" + self.config["worker_host_key_alias"], "-o", "ProxyJump=" + self.config["vm_host_ssh"], "-i", str(Path(self.config["worker_identity_file"]).expanduser()), self.config["worker_user"] + "@" + address]
        return command(args, batch, timeout=180)

    def bundle(self, sha):
        directory = self.root / "bundles"
        directory.mkdir(exist_ok=True)
        destination = directory / (sha + ".bundle")
        if not destination.exists():
            if shutil.disk_usage(self.root).free < 2 * 1024 ** 3:
                raise RuntimeError("Controller has less than 2 GiB free; refusing a new source fetch")
            repository = self.root / "source.git"
            if not repository.exists():
                command(["git", "init", "--bare", str(repository)])
                command(["git", "--git-dir", str(repository), "remote", "add", "origin", "https://github.com/" + self.config["source_repository"] + ".git"])
            git = ["git", "-c", "credential.helper=", "-c", "credential.helper=!gh auth git-credential", "-c", "pack.threads=1", "-c", "pack.windowMemory=32m", "--git-dir", str(repository)]
            command(git + ["fetch", "--no-tags", "origin", sha], timeout=180)
            command(git + ["update-ref", "refs/tendril-ci/build", sha])
            temporary = destination.with_suffix(".partial")
            command(git + ["bundle", "create", str(temporary), "refs/tendril-ci/build"], timeout=180)
            temporary.replace(destination)
        if destination.stat().st_size > 512 * 1024 * 1024:
            raise RuntimeError("Source bundle exceeds the controller's 512 MiB limit")
        with destination.open("rb") as stream:
            digest = hashlib.file_digest(stream, "sha256").hexdigest()
        return destination, digest

    def prune_bundles(self):
        staged = self.state["staged"]
        if len(staged) <= 3:
            return
        expired = staged[:-3]
        # Run only after the prior job has finished. Keep the three newest bundles.
        self.sftp(self.worker_address(), "".join(f'-rm /incoming/{sha}.bundle\n' for sha in expired))
        for sha in expired:
            (self.root / "bundles" / (sha + ".bundle")).unlink(missing_ok=True)
        self.state["staged"] = staged[-3:]
        self.persist()

    def source_status(self, active, state, description, url=None):
        if active["suite"] == "diagnostic":
            return
        context = "self-hosted/linux" + ("/" + active["suite"] if active["suite"] != "all" else "")
        body = {"state": state, "context": context, "description": description[:140]}
        if url:
            body["target_url"] = url
        gh("repos/" + self.config["source_repository"] + "/statuses/" + active["sha"], body)

    def start(self, sha, suite="all", intentional_failure=False):
        if not SHA.fullmatch(sha):
            raise ValueError("An exact 40-character source commit is required")
        address = self.worker_address()
        digest = "0" * 64
        if suite != "diagnostic":
            bundle, digest = self.bundle(sha)
            if sha not in self.state["staged"]:
                temporary = "/incoming/" + sha + ".partial"
                final = "/incoming/" + sha + ".bundle"
                self.sftp(address, f'put "{bundle}" {temporary}\nchmod 640 {temporary}\nrename {temporary} {final}\n')
                self.state["staged"].append(sha)
                self.persist()
        active = {"sha": sha, "suite": suite, "request_id": uuid.uuid4().hex, "created": time.time(), "phase": "dispatching"}
        self.source_status(active, "pending", "Waiting for the private Linux worker")
        self.state["active"] = active
        self.persist()  # Record intent before the non-idempotent dispatch request.
        body = {"ref": "main", "inputs": {"source_sha": sha, "bundle_sha256": digest, "request_id": active["request_id"], "suite": suite, "intentional_failure": intentional_failure}}
        gh("repos/" + self.config["control_repository"] + "/actions/workflows/linux.yml/dispatches", body)
        event("dispatched", sha=sha, suite=suite, request_id=active["request_id"])

    def poll(self):
        active = self.state.get("active")
        if not active:
            return None
        repository = "repos/" + self.config["control_repository"]
        if not active.get("run_id"):
            runs = gh(repository + "/actions/workflows/linux.yml/runs?event=workflow_dispatch&per_page=30")["workflow_runs"]
            matches = [run for run in runs if active["request_id"] in run.get("display_title", "")]
            if len(matches) > 1:
                raise RuntimeError("More than one workflow run matches the durable dispatch intent")
            if not matches:
                if time.time() - active["created"] > 600 and active["phase"] != "unknown":
                    active["phase"] = "unknown"
                    self.persist()
                    self.source_status(active, "error", "Dispatch outcome unconfirmed; inspect the private CI controller")
                    event("dispatch_unknown", request_id=active["request_id"])
                return None  # Never silently submit another run after an ambiguous dispatch.
            active["run_id"] = matches[0]["id"]
            self.persist()
        run = gh(repository + "/actions/runs/" + str(active["run_id"]))
        if active["phase"] != run["status"]:
            active["phase"] = run["status"]
            self.persist()
            event("run_state", sha=active["sha"], state=run["status"], url=run["html_url"])
        if run["status"] != "completed":
            if run["status"] in ("queued", "pending") and time.time() - active["created"] > 600 and not active.get("queue_attention"):
                self.source_status(active, "error", "Linux worker queued for over 10 minutes; inspect runner availability", run["html_url"])
                active["queue_attention"] = True
                self.persist()
                event("worker_unavailable", url=run["html_url"])
            return None
        success = run["conclusion"] == "success"
        self.source_status(active, "success" if success else "failure", "Linux checks " + str(run["conclusion"]), run["html_url"])
        self.state["last"] = {**active, "conclusion": run["conclusion"], "url": run["html_url"]}
        if active["suite"] == "all":
            self.state["last_main_sha"] = active["sha"]
        del self.state["active"]
        self.persist()
        event("completed", sha=active["sha"], conclusion=run["conclusion"], url=run["html_url"])
        try:
            self.prune_bundles()
        except Exception as exc:
            event("maintenance_attention", message=str(exc))
        return success


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("--config", required=True)
    parser.add_argument("--once", action="store_true")
    parser.add_argument("--sha")
    parser.add_argument("--suite", choices=("all", "native", "lab", "diagnostic"), default="all")
    parser.add_argument("--intentional-failure", action="store_true")
    args = parser.parse_args()
    if not args.once and (args.sha or args.intentional_failure or args.suite != "all"):
        parser.error("--sha, --suite and --intentional-failure require --once")
    controller = Controller(json.loads(Path(args.config).read_text()))
    if args.once:
        if controller.state.get("active"):
            raise RuntimeError("Recover the existing active dispatch before starting another")
        sha = args.sha or gh("repos/" + controller.config["source_repository"] + "/commits/" + urllib.parse.quote(controller.config.get("source_branch", "main"), safe=""))["sha"]
        controller.start(sha, args.suite, args.intentional_failure)
        while True:
            result = controller.poll()
            if result is not None:
                return 0 if result else 1
            time.sleep(5)
    error = None
    while True:
        try:
            controller.poll()
            if not controller.state.get("active"):
                sha = gh("repos/" + controller.config["source_repository"] + "/commits/" + urllib.parse.quote(controller.config.get("source_branch", "main"), safe=""))["sha"]
                if sha != controller.state.get("last_main_sha"):
                    controller.start(sha)
            error = None
        except Exception as exc:
            message = str(exc)
            if message != error:
                event("attention", message=message)
                error = message
        controller.state["last_poll"] = time.time()
        controller.persist()
        time.sleep(controller.config.get("poll_seconds", 60))


if __name__ == "__main__":
    try:
        sys.exit(main())
    except Exception as exc:
        event("failed", message=str(exc))
        sys.exit(1)
