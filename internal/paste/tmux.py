# Copyright 2026 Daniil Antoshin
#
# Licensed under the Apache License, Version 2.0 (the "License");
# you may not use this file except in compliance with the License.
# You may obtain a copy of the License at
#
#     http://www.apache.org/licenses/LICENSE-2.0
#
# Unless required by applicable law or agreed to in writing, software
# distributed under the License is distributed on an "AS IS" BASIS,
# WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
# See the License for the specific language governing permissions and
# limitations under the License.

import base64
import os
from pathlib import Path
import re
import select
import shlex
import subprocess
import sys
import time


SCRIPT = Path(__file__).absolute()
CHANNEL = SCRIPT.parent
PNG_MIME = b"aW1hZ2UvcG5n"
READ_PNG = b"\x1b]5522;type=read;" + PNG_MIME
REQUEST = re.compile(re.escape(READ_PNG) + rb"(?:\x1b\\|\x07)")
MODE_REPORT = b"\x1b[?5522;2$y"
PNG_SIGNATURE = b"\x89PNG\r\n\x1a\n"
# Keep each encoded packet below fx's 8 KiB parser limit.
CHUNK_SIZE = 3 * 1024


def tmux(*args):
    return subprocess.run(
        ["tmux", *args], stdout=subprocess.PIPE, stderr=subprocess.DEVNULL,
        text=True, check=False,
    )


def watch(session):
    # tmux expands formats and strftime in the command before passing it to sh.
    command = "exec python3 " + shlex.quote(str(SCRIPT))
    command = command.replace("#", "##").replace("%", "%%")
    quoted = '"' + re.sub(r'[\\$"]', lambda match: "\\" + match[0], command) + '"'
    while CHANNEL.is_dir():
        panes = tmux(
            "list-panes", "-s", "-t", f"={session}:",
            "-F", "#{?#{||:#{pane_pipe},#{pane_dead}},,#{pane_id}}",
        )
        for pane in panes.stdout.split():
            # Check again in tmux's command queue since an existing pipe may
            # have appeared since list-panes. In tmux, pipe-pane -o toggles it.
            tmux(
                "if-shell", "-F", "-t", pane, "#{||:#{pane_pipe},#{pane_dead}}",
                "", f"pipe-pane -IO -t {pane} {quoted}",
            )
        time.sleep(0.5)


def packet(status, data=b""):
    sys.stdout.buffer.write(b"\x1b]5522;type=read:status=" + status + data + b"\x1b\\")


def reply():
    sys.stdout.buffer.write(MODE_REPORT)
    sys.stdout.buffer.flush()
    env = dict(os.environ, XDG_RUNTIME_DIR=str(CHANNEL.parent.parent))
    for name in ("DISPLAY", "WAYLAND_DISPLAY", "WAYLAND_SOCKET"):
        env.pop(name, None)
    try:
        image = subprocess.run(
            [str(CHANNEL / "wl-paste"), "--type", "image/png"], env=env,
            stdout=subprocess.PIPE, stderr=subprocess.DEVNULL, check=True,
            timeout=10,
        ).stdout
    except (OSError, subprocess.SubprocessError):
        image = b""

    packet(b"OK")
    if image.startswith(PNG_SIGNATURE):
        for start in range(0, len(image), CHUNK_SIZE):
            payload = base64.b64encode(image[start:start + CHUNK_SIZE])
            packet(b"DATA:mime=" + PNG_MIME + b";" + payload)
    packet(b"DONE")
    sys.stdout.buffer.flush()


def bridge():
    pending = b""
    while CHANNEL.is_dir():
        if not select.select([0], [], [], 1)[0]:
            continue
        data = os.read(0, 4096)
        if not data:
            return
        pending += data
        end = 0
        for request in REQUEST.finditer(pending):
            reply()
            end = request.end()
        # Keep enough trailing bytes for a request split across reads.
        pending = pending[max(end, len(pending) - len(READ_PNG) - 1):]


if len(sys.argv) > 1:
    watch(sys.argv[1])
else:
    bridge()
