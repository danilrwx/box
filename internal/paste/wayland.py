#!/usr/bin/env python3
# Put here by box.
"""A Wayland data-control socket for images in and text out."""

import array
import os
import select
import socket
import socketserver
import struct
import subprocess
import sys
import tempfile
import threading


MANAGER = b"ext_data_control_manager_v1"
GLOBALS = {1: (b"wl_seat", 2), 2: (MANAGER, 1)}
PNG = b"image/png"
TEXT = (b"text/plain;charset=utf-8", b"text/plain", b"UTF8_STRING")
# Keep this in sync with maxCopyBytes in paste.go.
MAX_COPY_BYTES = 8 << 20
SERVER_IDS = 0xff000000


def words(*values):
    return struct.pack(f"={len(values)}I", *values)


def string(value):
    size = len(value) + 1
    return words(size) + value + bytes(1 + (-size % 4))


def read_string(payload, offset=0):
    size, = struct.unpack_from("=I", payload, offset)
    start = offset + 4
    end = start + size
    if not size or end > len(payload) or payload[end - 1] != 0:
        raise ValueError("invalid Wayland string")
    return bytes(payload[start:end - 1]), end + (-size % 4)


class Client(socketserver.BaseRequestHandler):
    def handle(self):
        self.request.settimeout(10)
        self.objects = {1: b"wl_display"}
        self.sources = {}
        self.fds = []
        self.transfers = []
        self.next_offer = SERVER_IDS
        try:
            while True:
                obj, header = struct.unpack("=II", self.read(8))
                size = header >> 16
                if size < 8 or size % 4:
                    return
                self.dispatch(obj, header & 0xFFFF, self.read(size - 8))
        except (EOFError, KeyError, OSError, ValueError, struct.error):
            pass
        finally:
            for fd in self.fds:
                os.close(fd)
            for transfer in self.transfers:
                try:
                    transfer.wait(timeout=5)
                except subprocess.TimeoutExpired:
                    transfer.kill()
                    transfer.wait()

    def read(self, length):
        result = bytearray()
        while len(result) < length:
            fd_size = array.array("i").itemsize
            data, control, flags, _ = self.request.recvmsg(
                length - len(result), socket.CMSG_SPACE(fd_size),
                socket.MSG_CMSG_CLOEXEC,
            )
            for level, kind, value in control:
                if level == socket.SOL_SOCKET and kind == socket.SCM_RIGHTS:
                    received = array.array("i")
                    received.frombytes(value)
                    self.fds.extend(received)
            if flags & socket.MSG_CTRUNC:
                raise ValueError("truncated file descriptor")
            if not data:
                raise EOFError
            result.extend(data)
        return result

    def event(self, obj, opcode, payload, fd=None):
        header = ((8 + len(payload)) << 16) | opcode
        packet = words(obj, header) + payload
        if fd is None:
            self.request.sendall(packet)
        else:
            control = [(socket.SOL_SOCKET, socket.SCM_RIGHTS, array.array("i", [fd]))]
            sent = self.request.sendmsg([packet], control)
            self.request.sendall(packet[sent:])

    def destroy(self, obj):
        del self.objects[obj]
        self.sources.pop(obj, None)
        if obj < SERVER_IDS:
            self.event(1, 1, words(obj))  # wl_display.delete_id

    def dispatch(self, obj, opcode, payload):
        interface = self.objects[obj]
        if interface == b"wl_display":
            new_id, = struct.unpack("=I", payload)
            if opcode == 0:  # sync
                self.event(new_id, 0, words(0))
                self.event(1, 1, words(new_id))
            elif opcode == 1:  # get_registry
                self.objects[new_id] = b"wl_registry"
                for name, (kind, version) in GLOBALS.items():
                    self.event(new_id, 0, words(name) + string(kind) + words(version))
            return

        if interface == b"wl_registry" and opcode == 0:  # bind
            name, = struct.unpack_from("=I", payload)
            kind, offset = read_string(payload, 4)
            version, new_id = struct.unpack_from("=II", payload, offset)
            expected, maximum = GLOBALS[name]
            if kind != expected or not 1 <= version <= maximum:
                raise ValueError("invalid Wayland global")
            self.objects[new_id] = kind
            if kind == b"wl_seat":
                self.event(new_id, 0, words(0))  # capabilities
                if version >= 2:
                    self.event(new_id, 1, string(b"box"))
            return

        if interface == MANAGER and opcode == 0:  # create_data_source
            source, = struct.unpack("=I", payload)
            self.objects[source] = b"source"
            self.sources[source] = set()
            return

        if interface == MANAGER and opcode == 1:  # get_data_device
            device, seat = struct.unpack("=II", payload)
            if self.objects[seat] != b"wl_seat":
                raise ValueError("invalid Wayland seat")
            offer = self.next_offer
            self.next_offer += 1
            self.objects[device] = b"device"
            self.objects[offer] = b"offer"
            self.event(device, 0, words(offer))  # data_offer
            self.event(offer, 0, string(PNG))
            self.event(device, 1, words(offer))  # selection
            self.event(device, 3, words(0))  # primary_selection
            return

        if interface == b"source" and opcode == 0:  # offer
            mime, _ = read_string(payload)
            self.sources[obj].add(mime)
            return

        if interface == b"device" and opcode in (0, 2):  # set_selection or set_primary_selection
            source, = struct.unpack("=I", payload)
            if source:
                offered = self.sources[source]
                mime = next((mime for mime in TEXT if mime in offered), None)
                if opcode == 0 and mime:
                    self.copy(source, mime)
                self.event(source, 1, b"")  # cancelled: box needs no continued ownership
            return

        if interface == b"offer" and opcode == 0:  # receive
            mime, _ = read_string(payload)
            if not self.fds:
                raise ValueError("missing Wayland file descriptor")
            with os.fdopen(self.fds.pop(0), "wb") as target:
                if mime == PNG:
                    # The client completes a round trip before reading the pipe.
                    self.transfers = [p for p in self.transfers if p.poll() is None]
                    self.transfers.append(subprocess.Popen(
                        [self.server.reader, "--type", "image/png"],
                        stdout=target, stderr=subprocess.DEVNULL,
                    ))
            return

        if (interface, opcode) in ((MANAGER, 2), (b"device", 1), (b"offer", 1), (b"source", 1)):
            self.destroy(obj)
            return
        raise ValueError("unsupported Wayland request")

    def copy(self, source, mime):
        read_fd, write_fd = os.pipe()
        try:
            self.event(source, 0, string(mime), write_fd)  # send
            threading.Thread(target=queue_copy, args=(read_fd,), daemon=True).start()
        except (OSError, RuntimeError):
            os.close(read_fd)
            raise
        finally:
            os.close(write_fd)


def queue_copy(fd):
    # Finish reading before placing a request in the FIFO. The image channel
    # can keep serving requests while the Wayland client produces the text.
    name = None
    try:
        with os.fdopen(fd, "rb", buffering=0) as source:
            with tempfile.NamedTemporaryFile(prefix="copy.", dir=".", delete=False) as target:
                name = target.name
                size = 0
                while select.select([source], [], [], 5)[0]:
                    chunk = source.read(65536)
                    if not chunk:
                        break
                    size += len(chunk)
                    if size > MAX_COPY_BYTES:
                        return
                    target.write(chunk)
                else:
                    return

        request = os.open("req", os.O_WRONLY | os.O_NONBLOCK)
        try:
            identifier = os.path.basename(name).split(".", 1)[1]
            os.write(request, f"{identifier} copy\n".encode())
            name = None  # The channel owns the file after the request is queued.
        finally:
            os.close(request)
    except OSError:
        pass
    finally:
        if name:
            try:
                os.unlink(name)
            except FileNotFoundError:
                pass


class ClipboardServer(socketserver.ThreadingUnixStreamServer):
    daemon_threads = True

    def __init__(self, path, reader, parent):
        self.reader = reader
        self.parent = parent
        super().__init__(path, Client)

    def service_actions(self):
        if os.getppid() != self.parent:
            raise SystemExit


server = ClipboardServer("wayland", sys.argv[1], int(sys.argv[2]))
try:
    with server:
        server.serve_forever()
finally:
    os.unlink(server.server_address)
