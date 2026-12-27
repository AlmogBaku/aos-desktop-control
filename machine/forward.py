#!/opt/venv/bin/python -I
"""Native-messaging host: carries messages between the recorder extension and service.py's socket."""

import socket
import struct
import sys
import threading

MAX = 16 * 1024


def commands(sock):
    for line in sock.makefile("rb"):
        body = line.strip()
        sys.stdout.buffer.write(struct.pack("=I", len(body)) + body)
        sys.stdout.buffer.flush()


def main():
    sock = socket.socket(socket.AF_UNIX)
    sock.connect("/tmp/home/records.sock")
    threading.Thread(target=commands, args=(sock,), daemon=True).start()
    while len(head := sys.stdin.buffer.read(4)) == 4:
        body = sys.stdin.buffer.read(struct.unpack("=I", head)[0])
        if len(body) <= MAX:
            sock.sendall(body.replace(b"\n", b" ") + b"\n")


if __name__ == "__main__":
    main()
