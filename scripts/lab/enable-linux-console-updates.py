#!/usr/bin/env python3
"""Enroll an existing direct, root-owned systemd endpoint in console updates."""

import argparse
import datetime as dt
import fcntl
import hashlib
import json
import os
from pathlib import Path
import re
import secrets
import shutil
import stat
import subprocess
import tempfile
import time


def require(value, message):
    if not value:
        raise RuntimeError(message)


def trusted(path, directory=False):
    path = Path(path)
    require(
        path.is_absolute() and path.resolve(strict=True) == path,
        "Noncanonical input path",
    )
    require(
        re.fullmatch(r"/[A-Za-z0-9_./-]+", str(path)),
        "Unsupported systemd path characters",
    )
    for p in (path, *path.parents):
        st = p.stat()
        require(
            st.st_uid == 0 and not st.st_mode & 0o022,
            "Unprotected installation path: " + str(p),
        )
    require(path.is_dir() if directory else path.is_file(), "Unexpected input type")
    return path


def digest(path):
    h = hashlib.sha256()
    with path.open("rb") as f:
        for block in iter(lambda: f.read(262144), b""):
            h.update(block)
    return h.hexdigest()


def atomic(path, data, mode=0o600, exclusive=False):
    with tempfile.NamedTemporaryFile(dir=path.parent, delete=False) as f:
        part = Path(f.name)
        try:
            os.fchmod(f.fileno(), mode)
            if isinstance(data, Path):
                with data.open("rb") as src:
                    shutil.copyfileobj(src, f)
            else:
                f.write(data)
            f.flush()
            os.fsync(f.fileno())
        except BaseException:
            part.unlink(missing_ok=True)
            raise
    try:
        if exclusive:
            os.link(part, path)
        else:
            os.replace(part, path)
    finally:
        part.unlink(missing_ok=True)


def as_json(value):
    return (json.dumps(value, separators=(",", ":")) + "\n").encode()


def ctl(*args):
    return subprocess.check_output(
        ["/usr/bin/systemctl", *map(str, args)], text=True, timeout=50
    ).strip()


def setting(unit, key):
    return ctl("show", unit, "-p", key, "--value")


def process_matches(pid, binary, config):
    if pid <= 0:
        return False
    proc = Path("/proc") / str(pid)
    try:
        args = (proc / "cmdline").read_bytes().split(b"\0")
        return os.readlink(proc / "exe") == str(binary) and args == [
            os.fsencode(binary),
            b"-config",
            os.fsencode(config),
            b"",
        ]
    except FileNotFoundError:
        return False


def load(path):
    return json.loads(path.read_bytes())


def wait_for(test, seconds, message):
    until = time.monotonic() + seconds
    while time.monotonic() < until:
        if test():
            return
        time.sleep(0.4)
    raise RuntimeError(message)


def main():
    p = argparse.ArgumentParser(description=__doc__)
    for name in (
        "endpoint",
        "endpoint-config",
        "signed-updater",
        "updater-sha256",
        "public-key",
        "pin-file-sha256",
    ):
        p.add_argument("--" + name, required=True)
    a = p.parse_args()
    os.umask(0o077)
    require(os.geteuid() == 0, "Run as the root endpoint installer")
    ep, cfg, image, pin = map(
        trusted, (a.endpoint, a.endpoint_config, a.signed_updater, a.public_key)
    )
    require(
        digest(image) == a.updater_sha256 and digest(pin) == a.pin_file_sha256,
        "Signed bootstrap bytes or publisher pin differ",
    )
    old = load(cfg)
    state = trusted(old["state_dir"], directory=True)
    unit = "tendril-endpoint.service"
    mgrunit = "tendril-installation.service"
    root = cfg.parent / "installation"
    root.mkdir(mode=0o700, exist_ok=True)
    trusted(root, directory=True)
    guard = (root / "provision.lock").open("a")
    fcntl.flock(guard, fcntl.LOCK_EX | fcntl.LOCK_NB)
    supervisor = ep.parent / "tendril-updater"
    manager = ep.parent / "tendril-installation"
    nested = root / "supervisor.json"
    config = root / "manager.json"
    dropdir = Path("/etc/systemd/system/tendril-endpoint.service.d")
    drop = dropdir / "80-console-updates.conf"
    anchor = Path("/etc/systemd/system") / mgrunit
    require(
        setting(unit, "User") in ("", "root")
        and setting(unit, "ActiveState") == "active",
        "Expected active root system service",
    )

    def exact(action, binary, conf):
        return (
            action.count("argv[]=") == 1
            and f"path={binary} ; argv[]={binary} -config {conf} ;" in action
        )

    def provision(path, content, mode=0o600):
        if path.exists():
            require(
                trusted(path).read_bytes() == content,
                "Conflicting installation file: " + str(path),
            )
        else:
            atomic(path, content, mode, exclusive=True)

    service = f"[Unit]\nDescription=Tendril installation manager\nAfter=network-online.target\nRequiresMountsFor={root}\n[Service]\nType=simple\nExecStart={manager} -config {config}\nRestart=on-failure\nRestartSec=5\nUMask=0077\n[Install]\nWantedBy=multi-user.target\n"

    def enable_manager():
        require(
            digest(trusted(manager)) == a.updater_sha256, "Installed manager differs"
        )
        installed = load(trusted(config))
        require(
            installed.get("feed") == "broker://release/installation.json"
            and installed.get("endpoint_config") == str(cfg)
            and installed.get("binary") == str(ep)
            and digest(trusted(installed["public_key"])) == a.pin_file_sha256
            and installed.get("installation")
            == {"supervisor_binary": str(supervisor), "supervisor_config": str(nested)},
            "Conflicting installation manager configuration",
        )
        subprocess.run(
            [manager, "-config", config, "-check-config"], check=True, timeout=20
        )
        if not anchor.exists():
            lookup = subprocess.run(
                ["/usr/bin/systemctl", "show", mgrunit, "-p", "LoadState", "--value"],
                capture_output=True,
                text=True,
                timeout=10,
            )
            require(lookup.stdout.strip() == "not-found", "Conflicting system service")
        if anchor.is_file() and trusted(anchor).read_text() == service:
            if (
                exact(setting(mgrunit, "ExecStart"), manager, config)
                and setting(mgrunit, "ActiveState") == "active"
                and setting(mgrunit, "UnitFileState") == "enabled"
            ):
                return
        provision(anchor, service.encode(), 0o644)
        ctl("daemon-reload")
        require(
            exact(setting(mgrunit, "ExecStart"), manager, config),
            "Unexpected effective manager service action",
        )
        ctl("enable", "--now", mgrunit)
        require(ctl("is-active", mgrunit) == "active", "Manager failed to start")

    original_action = setting(unit, "ExecStart")
    if exact(original_action, supervisor, nested):
        enable_manager()
        print("Independent Linux manager ready")
        return
    require(
        exact(original_action, ep, cfg),
        "Expected one matching direct endpoint service action",
    )
    missing = subprocess.run(
        ["/usr/bin/systemctl", "show", mgrunit, "-p", "LoadState", "--value"],
        capture_output=True,
        text=True,
        timeout=10,
    )
    require(
        not drop.exists()
        and not anchor.exists()
        and missing.stdout.strip() == "not-found",
        "Conflicting managed service",
    )
    pid = int(setting(unit, "MainPID"))
    require(
        process_matches(pid, ep, cfg),
        "Running endpoint differs from systemd configuration",
    )
    original = cfg.read_bytes()
    info = json.loads(subprocess.check_output([ep, "-build-info"], timeout=10))
    require(
        info.get("source_known") and not info.get("modified"),
        "Unidentified installed endpoint",
    )
    for dst in (manager, supervisor, root / "signing.pub"):
        src = pin if dst.name == "signing.pub" else image
        if dst.exists():
            require(
                digest(trusted(dst)) == digest(src),
                "Existing installation file differs: " + str(dst),
            )
        else:
            atomic(dst, src, 0o600 if src == pin else 0o755, exclusive=True)
    present = Path(old.get("presence_file") or root / "presence.json")
    trusted(present.parent, directory=True)
    if present.exists():
        trusted(present)
    common = {
        "binary": str(ep),
        "endpoint_config": str(cfg),
        "public_key": str(root / "signing.pub"),
        "manual_only": True,
    }
    provision(
        nested,
        as_json(
            dict(
                common,
                state_dir=str(root / "supervisor-state"),
                feed=str(root / "endpoint-feed.json"),
            )
        ),
    )
    provision(
        config,
        as_json(
            dict(
                common,
                state_dir=str(root / "manager-state"),
                feed="broker://release/installation.json",
                supervisor_control=True,
                installation={
                    "supervisor_binary": str(supervisor),
                    "supervisor_config": str(nested),
                },
            )
        ),
    )
    dropdir.mkdir(exist_ok=True, mode=0o755)
    trusted(dropdir, directory=True)
    override = f"[Service]\nExecStart=\nExecStart={supervisor} -config {nested}\nKillMode=control-group\n"
    nonce = secrets.token_hex(16)
    request = state / "update-request.json"
    ready = state / "update-ready.json"
    owns_request = False
    stopped = changed = drop_written = False

    def release_request():
        if owns_request and request.exists() and load(request).get("nonce") == nonce:
            request.unlink()

    def idle_ack():
        if not ready.exists():
            return False
        data = load(ready)
        return (
            data.get("nonce") == nonce
            and data.get("pid") == pid
            and process_matches(pid, ep, cfg)
        )

    try:
        if not old.get("presence_file"):
            provision(root / "endpoint.before.json", original)
            require(cfg.read_bytes() == original, "Endpoint configuration changed")
            atomic(
                cfg,
                as_json(dict(old, presence_file=str(present))),
                stat.S_IMODE(cfg.stat().st_mode),
            )
            changed = True
        subprocess.run(
            [supervisor, "-config", nested, "-check-config"], check=True, timeout=20
        )
        expiry = dt.datetime.now(dt.timezone.utc) + dt.timedelta(seconds=95)
        atomic(
            request,
            as_json({"nonce": nonce, "expires": expiry.isoformat()}),
            exclusive=True,
        )
        owns_request = True
        wait_for(idle_ack, 65, "Endpoint did not acknowledge its own idle drain")
        require(
            int(setting(unit, "MainPID")) == pid
            and exact(setting(unit, "ExecStart"), ep, cfg),
            "Service identity changed",
        )
        ctl("stop", unit)
        stopped = True
        release_request()
        atomic(drop, override.encode(), 0o644, exclusive=True)
        drop_written = True
        ctl("daemon-reload")
        started = time.time()
        ctl("start", unit)

        def connected():
            if not present.exists():
                return False
            s = load(present)
            sup = int(setting(unit, "MainPID"))
            child = s.get("pid", 0)
            if not (
                s.get("state") == "Connected"
                and s.get("build", {}).get("commit") == info["commit"]
                and not s.get("build", {}).get("modified")
                and present.stat().st_mtime >= started
                and process_matches(sup, supervisor, nested)
                and process_matches(child, ep, cfg)
            ):
                return False
            return (
                "PPid:\t" + str(sup)
                in (Path("/proc") / str(child) / "status").read_text().splitlines()
            )

        wait_for(
            connected,
            75,
            "Supervised endpoint did not reconnect with its original build",
        )
        stopped = False
    except BaseException:
        release_request()
        if stopped:
            ctl("stop", unit)
        if drop_written and drop.read_text() == override:
            drop.unlink()
            ctl("daemon-reload")
        if changed:
            atomic(cfg, original, stat.S_IMODE(cfg.stat().st_mode))
        if stopped:
            ctl("start", unit)
        raise
    enable_manager()
    print("Independent Linux console update manager installed")


if __name__ == "__main__":
    main()
