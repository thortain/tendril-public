"""Opaque TLS forwarding for a local ADB-reversed Android emulator.

The broker's real listener stays on its private LAN address. This helper binds
only loopback and forwards unchanged bytes to that broker; endpoint TLS still
verifies the broker certificate and hostname. Not needed by the physical phone.
"""
import argparse
import select
import socket
import socketserver

parser = argparse.ArgumentParser()
parser.add_argument("--broker", required=True)
parser.add_argument("--broker-port", type=int, default=9443)
parser.add_argument("--port", type=int, default=19443)
args = parser.parse_args()


class Handler(socketserver.BaseRequestHandler):
    def handle(self):
        try:
            with socket.create_connection((args.broker, args.broker_port), timeout=10) as remote:
                remote.settimeout(None)
                peers = (self.request, remote)
                while True:
                    ready, _, _ = select.select(peers, (), (), 60)
                    for src in ready:
                        data = src.recv(65536)
                        if not data:
                            return
                        dest = remote if src is self.request else self.request
                        dest.sendall(data)
        except OSError:
            return


class Server(socketserver.ThreadingTCPServer):
    daemon_threads = True
    allow_reuse_address = True


with Server(("127.0.0.1", args.port), Handler) as server:
    server.serve_forever()
