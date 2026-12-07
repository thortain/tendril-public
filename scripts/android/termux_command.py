"""Type a non-secret provisioning script into the selected Termux terminal.

The selected phone must already be unlocked with Termux foreground. Private
enrollment tokens remain on the broker host and private keys remain inside
Termux. Neither belongs in this script, typed input or the public-file bridge.
This helper does not bypass Android permissions.
"""
import argparse
import base64
from pathlib import Path
import subprocess

parser = argparse.ArgumentParser()
parser.add_argument("--adb", required=True)
parser.add_argument("--serial", required=True)
parser.add_argument("--script", required=True, type=Path)
args = parser.parse_args()
payload = base64.b64encode(args.script.read_text(encoding="utf-8-sig").encode("utf-8")).decode("ascii")
command = "echo " + payload + "|base64 -d|bash"
subprocess.run(
    [args.adb, "-s", args.serial, "shell", "input text '" + command.replace(" ", "%s") + "'"],
    check=True,
)
subprocess.run([args.adb, "-s", args.serial, "shell", "input", "keyevent", "66"], check=True)
