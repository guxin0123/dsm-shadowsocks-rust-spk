#!/usr/bin/env python3
"""End-to-end test through the package-managed ssserver.

Starts only sslocal as the client plus local TCP/UDP echo targets. The managed
ssserver must already be running. The password is read from the client config
and never printed.
"""

import argparse
import hashlib
import json
import os
from pathlib import Path
import socket
import socketserver
import struct
import subprocess
import sys
import threading
import time

LOOPBACK = "127.0.0.1"


class TCPServer(socketserver.ThreadingTCPServer):
    allow_reuse_address = True
    daemon_threads = True


class UDPServer(socketserver.ThreadingUDPServer):
    allow_reuse_address = True
    daemon_threads = True


class TCPEcho(socketserver.BaseRequestHandler):
    def handle(self):
        self.request.settimeout(5)
        try:
            while True:
                data = self.request.recv(65536)
                if not data:
                    return
                self.request.sendall(data)
        except (OSError, socket.timeout):
            return


class UDPEcho(socketserver.BaseRequestHandler):
    def handle(self):
        data, sock = self.request
        sock.sendto(data, self.client_address)


def recv_exact(sock, size):
    parts = []
    remaining = size
    while remaining:
        part = sock.recv(remaining)
        if not part:
            raise RuntimeError("unexpected EOF")
        parts.append(part)
        remaining -= len(part)
    return b"".join(parts)


def read_address(sock):
    head = recv_exact(sock, 4)
    if head[0] != 5:
        raise RuntimeError("not a SOCKS5 reply")
    if head[3] == 1:
        host = socket.inet_ntoa(recv_exact(sock, 4))
    elif head[3] == 4:
        host = socket.inet_ntop(socket.AF_INET6, recv_exact(sock, 16))
    elif head[3] == 3:
        host = recv_exact(sock, recv_exact(sock, 1)[0]).decode("ascii")
    else:
        raise RuntimeError("unsupported SOCKS5 address type")
    port = struct.unpack("!H", recv_exact(sock, 2))[0]
    return head, host, port


def greeting(sock):
    sock.sendall(b"\x05\x01\x00")
    if recv_exact(sock, 2) != b"\x05\x00":
        raise RuntimeError("SOCKS5 no-auth negotiation failed")


def tcp_echo(port, target_port, payload):
    with socket.create_connection((LOOPBACK, port), timeout=5) as sock:
        sock.settimeout(5)
        greeting(sock)
        sock.sendall(b"\x05\x01\x00\x01" + socket.inet_aton(LOOPBACK) + struct.pack("!H", target_port))
        head, _, _ = read_address(sock)
        if head[1] != 0:
            raise RuntimeError("SOCKS5 CONNECT failed: %d" % head[1])
        sock.sendall(payload)
        if recv_exact(sock, len(payload)) != payload:
            raise RuntimeError("TCP payload mismatch")


def udp_echo(port, target_port, payload):
    with socket.create_connection((LOOPBACK, port), timeout=5) as control:
        control.settimeout(5)
        greeting(control)
        control.sendall(b"\x05\x03\x00\x01" + socket.inet_aton("0.0.0.0") + b"\x00\x00")
        head, relay_host, relay_port = read_address(control)
        if head[1] != 0:
            raise RuntimeError("SOCKS5 UDP ASSOCIATE failed: %d" % head[1])
        if relay_host in ("0.0.0.0", "::"):
            relay_host = LOOPBACK
        destination = b"\x01" + socket.inet_aton(LOOPBACK) + struct.pack("!H", target_port)
        with socket.socket(socket.AF_INET, socket.SOCK_DGRAM) as udp:
            udp.settimeout(5)
            udp.sendto(b"\x00\x00\x00" + destination + payload, (relay_host, relay_port))
            response, _ = udp.recvfrom(65535)
        if len(response) < 10 or response[:3] != b"\x00\x00\x00" or response[3] != 1:
            raise RuntimeError("malformed or unexpected SOCKS5 UDP response")
        if struct.unpack("!H", response[8:10])[0] != target_port or response[10:] != payload:
            raise RuntimeError("UDP source or payload mismatch")


def wait_port(port, proc, name, timeout=5):
    deadline = time.monotonic() + timeout
    while time.monotonic() < deadline:
        if proc.poll() is not None:
            raise RuntimeError("%s exited with status %s" % (name, proc.returncode))
        try:
            with socket.create_connection((LOOPBACK, port), timeout=0.25):
                return
        except OSError:
            time.sleep(0.05)
    raise RuntimeError("%s did not listen on port %d" % (name, port))


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("--sslocal", required=True)
    parser.add_argument("--client-config", required=True)
    parser.add_argument("--both", action="store_true", help="test TCP and UDP")
    parser.add_argument("--tcp-only", action="store_true")
    parser.add_argument("--udp-only", action="store_true")
    args = parser.parse_args()
    config_path = Path(args.client_config)
    client = json.loads(config_path.read_text())
    mode = client.get("mode", "tcp_and_udp")
    if args.tcp_only:
        want_tcp, want_udp = True, False
    elif args.udp_only:
        want_tcp, want_udp = False, True
    elif args.both:
        want_tcp, want_udp = True, True
    else:
        want_tcp = mode in ("tcp_only", "tcp_and_udp")
        want_udp = mode in ("udp_only", "tcp_and_udp")
    sslocal = Path(args.sslocal).resolve()
    print("CLIENT server=%s:%s method=%s mode=%s" % (
        client.get("server"), client.get("server_port"), client.get("method"), mode))
    print("CLIENT binary sha256=%s" % hashlib.sha256(sslocal.read_bytes()).hexdigest())

    tcp_server = TCPServer((LOOPBACK, 0), TCPEcho)
    udp_server = UDPServer((LOOPBACK, 0), UDPEcho)
    threading.Thread(target=tcp_server.serve_forever, daemon=True).start()
    threading.Thread(target=udp_server.serve_forever, daemon=True).start()
    log_path = Path(__file__).resolve().parent / "sslocal-e2e.log"
    stream = log_path.open("wb")
    proc = None
    try:
        proc = subprocess.Popen(
            [str(sslocal), "-c", str(config_path)], cwd=str(Path(__file__).resolve().parent),
            stdout=stream, stderr=subprocess.STDOUT,
        )
        wait_port(int(client["local_port"]), proc, "sslocal")
        if want_tcp:
            tcp_echo(int(client["local_port"]), tcp_server.server_address[1],
                     ("tcp-through-managed-ssserver-" + "t" * 1900).encode())
            print("TCP PASS")
        if want_udp:
            udp_echo(int(client["local_port"]), udp_server.server_address[1],
                     ("udp-through-managed-ssserver-" + "u" * 700).encode())
            print("UDP PASS")
        if not (want_tcp or want_udp):
            raise RuntimeError("no protocol selected")
        print("E2E PASS")
        return 0
    except Exception as exc:
        print("E2E FAIL: %s" % exc)
        try:
            text = log_path.read_text(errors="replace")[-3000:]
            if client.get("password"):
                text = text.replace(client["password"], "<redacted>")
            print("--- sslocal log ---\n" + text.strip())
        except OSError:
            pass
        return 1
    finally:
        if proc is not None:
            proc.terminate()
            try:
                proc.wait(timeout=3)
            except subprocess.TimeoutExpired:
                proc.kill()
                proc.wait(timeout=3)
        stream.close()
        tcp_server.shutdown()
        udp_server.shutdown()
        tcp_server.server_close()
        udp_server.server_close()


if __name__ == "__main__":
    sys.exit(main())
