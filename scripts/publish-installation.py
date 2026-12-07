"""Build a complete installation release and publish its signed feed atomically."""

import argparse
from datetime import datetime, timedelta, timezone
import hashlib
import json
import os
from pathlib import Path
import re
import shutil
import subprocess
import tempfile


ROOT = Path(__file__).resolve().parents[1]
TARGETS = {
    "windows": ("amd64", "arm64"),
    "linux": ("amd64", "arm64"),
    "android": ("arm64", "amd64"),
}


def digest(path):
    with path.open("rb") as stream:
        return hashlib.file_digest(stream, "sha256").hexdigest()


def put_in_feed(source, destination, expected, *, manifest=False):
    """Create new objects under the feed's ACL and switch the manifest atomically."""
    if destination.is_symlink():
        raise ValueError("release destinations must be ordinary files")
    if destination.exists() and not manifest:
        if digest(destination) != expected:
            raise ValueError("existing release object has the wrong digest")
        return
    # Moving or hard-linking a private build output directly can leave the
    # broker service without read access on Windows. Create the serving copy
    # in the feed itself. A partial copy never has a serveable object name.
    fd, name = tempfile.mkstemp(dir=destination.parent, prefix=".incoming-")
    temp = Path(name)
    try:
        with os.fdopen(fd, "wb") as output, source.open("rb") as incoming:
            shutil.copyfileobj(incoming, output, 1 << 20)
            output.flush()
            os.fsync(output.fileno())
        if digest(temp) != expected:
            raise ValueError("release object changed during publication")
        if manifest:
            os.replace(temp, destination)
        else:
            os.link(temp, destination)
    finally:
        temp.unlink(missing_ok=True)


def git(*args):
    return subprocess.check_output(["git", *args], cwd=ROOT, text=True).strip()


def build(args, destination, name, target, arch):
    env = dict(os.environ, GOOS=target, GOARCH=arch, CGO_ENABLED="0", GOTOOLCHAIN="local")
    linker = "-s -w -X github.com/thortain/tendril-public/internal/protocol.BuildVersion=" + args.version
    if target == "windows" and name != "tendril":
        linker = "-H=windowsgui " + linker
    flags = ["-trimpath", "-buildvcs=true", "-ldflags", linker]
    if target == "android":
        triple = {"arm64": "aarch64", "amd64": "x86_64"}[arch] + "-linux-android24"
        env.update(CGO_ENABLED="1", CC='"' + args.clang.as_posix() + '" --target=' + triple)
        flags.append("-buildmode=pie")
    subprocess.run([args.go, "build", *flags, "-o", destination, "./cmd/" + name],
                   cwd=ROOT, env=env, check=True)


def publish(args, feed, stage):
    revision = git("rev-parse", "HEAD")
    if git("status", "--porcelain"):
        raise ValueError("a clean checkout is required")
    if not re.fullmatch(r"[0-9]+\.[0-9]+\.[0-9]+(?:-[0-9A-Za-z.-]+)?", args.version):
        raise ValueError("invalid release version")
    # The current manifest never refers to objects that are still being built.
    now = datetime.now(timezone.utc).replace(microsecond=0)
    dates = {"built": now.isoformat(), "expires": (now + timedelta(days=args.days)).isoformat()}
    roles = []
    cli = stage / ("publisher.exe" if os.name == "nt" else "publisher")
    go_host = subprocess.check_output([args.go, "env", "GOHOSTOS", "GOHOSTARCH"], text=True).split()
    build(args, cli, "tendril", *go_host)
    for role in ("tendril-endpoint", "tendril-updater", "tendril-host"):
        artifacts = []
        for target, arches in TARGETS.items():
            if role == "tendril-host" and target != "windows":
                continue
            for arch in arches:
                temp = stage / "build"
                build(args, temp, role, target, arch)
                sha = digest(temp)
                name = "artifact-" + sha + ".bin"
                dest = stage / name
                temp.replace(dest)
                artifacts.append({"os": target, "arch": arch, "file": name,
                                  "sha256": sha, "size": dest.stat().st_size})
        roles.append({"component": role, "source_commit": revision, "version": args.version,
                      **dates, "artifacts": artifacts})
    if git("status", "--porcelain") or git("rev-parse", "HEAD") != revision:
        raise ValueError("source changed during the build")
    manifest = stage / "unsigned.json"
    manifest.write_text(json.dumps({"format": "tendril-installation-v1", "components": roles}), encoding="utf-8")
    signed = stage / "installation.json"
    subprocess.run([cli,"update","sign-installation","-file",manifest,"-key",args.key,"-out",signed],check=True)
    promote(stage, feed, stage, cli, args.public_key)


def promote(source, feed, work, cli, public_key):
    # Verify one immutable snapshot even if another process changes the source.
    snapshot = work / "verified-installation.json"
    with (source / "installation.json").open("rb") as stream:
        data = stream.read((1 << 20) + 1)
    if len(data) > 1 << 20:
        raise ValueError("release manifest exceeds the size limit")
    snapshot.write_bytes(data)
    verify = [cli, "update", "verify-publication", "-envelope", snapshot, "-pubkey", public_key, "-out"]
    subprocess.run([*verify, source], check=True)
    roles = json.loads(data)["release"]["components"]
    version = roles[0]["version"]
    expected_targets = {
        (role, platform, arch)
        for role in ("tendril-endpoint", "tendril-updater", "tendril-host")
        for platform, architectures in TARGETS.items()
        if role != "tendril-host" or platform == "windows"
        for arch in architectures
    }
    actual_targets = {(m["component"], a["os"], a["arch"]) for m in roles for a in m["artifacts"]}
    if actual_targets != expected_targets:
        raise ValueError("the release is missing a supported platform or component")
    previous = feed / "installation.json"
    if previous.is_symlink():
        raise ValueError("release manifest destination must be an ordinary file")
    if previous.exists():
        subprocess.run([cli, "update", "verify-installation", "-envelope", snapshot,
                        "-pubkey", public_key, "-file", installed_versions(previous, work),
                        "-out", source], check=True)
        old = json.loads(previous.read_bytes())["release"]["components"]
        if old[0]["version"] == version and release_objects(old) != release_objects(roles):
            raise ValueError("this release version already identifies different artifacts")
    for role in roles:
        for artifact in role["artifacts"]:
            name = artifact["file"]
            if name != "artifact-" + artifact["sha256"] + ".bin":
                raise ValueError("release object name must match its digest")
            put_in_feed(source / name, feed / name, artifact["sha256"])
    subprocess.run([*verify, feed], check=True)
    put_in_feed(snapshot, previous, hashlib.sha256(data).hexdigest(), manifest=True)
    print(f"{version} {roles[0]['source_commit']} published to {feed}", flush=True)


def release_objects(roles):
    return {(m["component"], a["os"], a["arch"]): (m["source_commit"], a["file"], a["size"], a["sha256"])
            for m in roles for a in m["artifacts"]}


def installed_versions(manifest, stage):
    old = json.loads(manifest.read_text(encoding="utf-8"))["release"]["components"]
    # The CLI runs on the publishing machine. Check the common native roles.
    path = stage / "installed.json"
    path.write_text(json.dumps({m["component"]:m["version"] for m in old
                                if m["component"] in ("tendril-endpoint","tendril-updater")}),encoding="utf-8")
    return path


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--version")
    parser.add_argument("--go", default="go")
    parser.add_argument("--clang",type=Path,help="Android NDK clang executable")
    parser.add_argument("--key",type=Path,help="protected signing key file")
    parser.add_argument("--from-release", type=Path, help="directory containing an already signed release")
    parser.add_argument("--verifier", type=Path, help="trusted local Tendril CLI for importing a signed release")
    parser.add_argument("--public-key",type=Path,required=True,help="pinned verification key")
    parser.add_argument("--feed",type=Path,required=True,help="private release publication directory")
    parser.add_argument("--days",type=int,default=90,choices=range(1,366),metavar="1..365")
    args=parser.parse_args()
    feed=args.feed.resolve()
    if feed.is_relative_to(ROOT):
        parser.error("select a feed outside the source checkout")
    if args.from_release:
        source = args.from_release.resolve()
        if (not source.is_dir() or not args.verifier or not args.verifier.is_file()
                or args.verifier.resolve().is_relative_to(source) or args.public_key.resolve().is_relative_to(source)
                or args.key or args.clang or args.version or feed.is_relative_to(source) or source.is_relative_to(feed)):
            parser.error("--from-release needs a separate feed, a trusted local verifier and an independent public key")
    elif not args.version or not args.key or not args.clang or not args.clang.is_file() or args.verifier:
        parser.error("building needs --version, --key and an installed --clang")
    feed.mkdir(parents=True,exist_ok=True)
    lock=feed / ".publish.lock"
    with lock.open("x") as owner:
        owner.write(str(os.getpid()))
    try:
        with tempfile.TemporaryDirectory(prefix=".publish-",dir=feed) as stage:
            if args.from_release:
                promote(source, feed, Path(stage), args.verifier.resolve(), args.public_key)
            else:
                publish(args,feed,Path(stage))
    finally:
        lock.unlink()


if __name__ == "__main__":
    main()
