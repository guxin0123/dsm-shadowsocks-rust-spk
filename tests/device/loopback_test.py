#!/usr/bin/env python3
"""Loopback-only interoperability check for the supplied shadowsocks-rust binaries.

Run from the directory containing this file, ssserver and sslocal. All listeners
are bound to 127.0.0.1, all temporary configs stay in this directory, and no
system configuration is changed. The ephemeral password is never printed.
"""

import hashlib
import json
import os
from pathlib import Path
import secrets
import socket
import socketserver
import struct
import subprocess
import sys
import threading
import time


ROOT = Path(__file__).resolve().parent
SERVER = ROOT / "ssserver"
CLIENT = ROOT / "sslocal"
METHODS = ("aes-256-gcm", "aes-128-gcm", "chacha20-ietf-poly1305")
LOOPBACK = "127.0.0.1"
FAILURES = []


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


def free_port():
    with socket.socket(socket.AF_INET, socket.SOCK_STREAM) as sock:
        sock.bind((LOOPBACK, 0))
        return sock.getsockname()[1]


def recv_exact(sock, size):
    chunks = []
    remaining = size
    while remaining:
        part = sock.recv(remaining)
        if not part:
            raise RuntimeError("unexpected EOF")
        chunks.append(part)
        remaining -= len(part)
    return b"".join(chunks)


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


def socks_greeting(sock):
    sock.sendall(b"\x05\x01\x00")
    if recv_exact(sock, 2) != b"\x05\x00":
        raise RuntimeError("SOCKS5 no-auth negotiation failed")


def tcp_echo_via_socks(socks_port, target_port, payload):
    with socket.create_connection((LOOPBACK, socks_port), timeout=5) as sock:
        sock.settimeout(5)
        socks_greeting(sock)
        request = b"\x05\x01\x00\x01" + socket.inet_aton(LOOPBACK) + struct.pack("!H", target_port)
        sock.sendall(request)
        head, _, _ = read_address(sock)
        if head[1] != 0:
            raise RuntimeError("SOCKS5 CONNECT failed with code %d" % head[1])
        sock.sendall(payload)
        if recv_exact(sock, len(payload)) != payload:
            raise RuntimeError("TCP payload mismatch")


def udp_echo_via_socks(socks_port, target_port, payload):
    with socket.create_connection((LOOPBACK, socks_port), timeout=5) as control:
        control.settimeout(5)
        socks_greeting(control)
        request = b"\x05\x03\x00\x01" + socket.inet_aton("0.0.0.0") + b"\x00\x00"
        control.sendall(request)
        head, relay_host, relay_port = read_address(control)
        if head[1] != 0:
            raise RuntimeError("SOCKS5 UDP ASSOCIATE failed with code %d" % head[1])
        if relay_host in ("0.0.0.0", "::"):
            relay_host = LOOPBACK
        if relay_port == 0:
            raise RuntimeError("SOCKS5 UDP relay returned port 0")
        destination = b"\x01" + socket.inet_aton(LOOPBACK) + struct.pack("!H", target_port)
        packet = b"\x00\x00\x00" + destination + payload
        with socket.socket(socket.AF_INET, socket.SOCK_DGRAM) as udp:
            udp.settimeout(5)
            udp.sendto(packet, (relay_host, relay_port))
            response, _ = udp.recvfrom(65535)
        if len(response) < 10 or response[:3] != b"\x00\x00\x00":
            raise RuntimeError("malformed SOCKS5 UDP response")
        if response[3] != 1 or response[4:8] != socket.inet_aton(LOOPBACK):
            raise RuntimeError("unexpected SOCKS5 UDP source address")
        if struct.unpack("!H", response[8:10])[0] != target_port:
            raise RuntimeError("unexpected SOCKS5 UDP source port")
        if response[10:] != payload:
            raise RuntimeError("UDP payload mismatch")


def wait_tcp(port, proc, name, timeout=5):
    deadline = time.monotonic() + timeout
    while time.monotonic() < deadline:
        if proc.poll() is not None:
            raise RuntimeError("%s exited with status %s" % (name, proc.returncode))
        try:
            with socket.create_connection((LOOPBACK, port), timeout=0.25):
                return
        except OSError:
            time.sleep(0.05)
    raise RuntimeError("%s did not listen on TCP port %d" % (name, port))


def rss_kib(pid):
    try:
        for line in Path("/proc/%d/status" % pid).read_text().splitlines():
            if line.startswith("VmRSS:"):
                return int(line.split()[1])
    except OSError:
        pass
    return None


def safe_log(path):
    try:
        text = path.read_text(errors="replace")[-4000:]
    except OSError:
        return "(no log)"
    return text.strip() or "(empty log)"


def stop_process(proc, stream):
    if proc.poll() is None:
        proc.terminate()
        try:
            proc.wait(timeout=3)
        except subprocess.TimeoutExpired:
            proc.kill()
            proc.wait(timeout=3)
    stream.close()


def run_method(method, tcp_port, udp_port):
    server_port = free_port()
    socks_port = free_port()
    while socks_port == server_port:
        socks_port = free_port()
    password = secrets.token_hex(32)
    server_cfg = ROOT / ("server-%s.json" % method)
    client_cfg = ROOT / ("client-%s.json" % method)
    server_log = ROOT / ("server-%s.log" % method)
    client_log = ROOT / ("client-%s.log" % method)
    common = {
        "server": LOOPBACK,
        "server_port": server_port,
        "password": password,
        "method": method,
        "mode": "tcp_and_udp",
        "timeout": 30,
    }
    server_object = dict(common)
    client_object = dict(common, local_address=LOOPBACK, local_port=socks_port)
    for path, obj in ((server_cfg, server_object), (client_cfg, client_object)):
        path.write_text(json.dumps(obj))
        os.chmod(path, 0o600)

    procs = []
    streams = []
    try:
        server_stream = server_log.open("wb")
        server_proc = subprocess.Popen(
            [str(SERVER), "-c", str(server_cfg)],
            cwd=str(ROOT), stdout=server_stream, stderr=subprocess.STDOUT,
        )
        streams.append(server_stream)
        procs.append(server_proc)
        wait_tcp(server_port, server_proc, "ssserver")

        client_stream = client_log.open("wb")
        client_proc = subprocess.Popen(
            [str(CLIENT), "-c", str(client_cfg)],
            cwd=str(ROOT), stdout=client_stream, stderr=subprocess.STDOUT,
        )
        streams.append(client_stream)
        procs.append(client_proc)
        wait_tcp(socks_port, client_proc, "sslocal")

        server_rss = rss_kib(server_proc.pid)
        client_rss = rss_kib(client_proc.pid)
        tcp_payload = ("tcp-roundtrip-" + method + "-" + "x" * 1900).encode("ascii")
        udp_payload = ("udp-roundtrip-" + method + "-" + "y" * 700).encode("ascii")
        tcp_echo_via_socks(socks_port, tcp_port, tcp_payload)
        udp_echo_via_socks(socks_port, udp_port, udp_payload)
        time.sleep(0.2)
        print(
            "RESULT method=%s tcp=PASS udp=PASS server_rss_kib=%s client_rss_kib=%s"
            % (method, server_rss, client_rss),
            flush=True,
        )
    except Exception as exc:
        FAILURES.append(method)
        print("FAIL method=%s error=%s" % (method, exc), flush=True)
        print("--- ssserver log ---\n%s" % safe_log(server_log), flush=True)
        print("--- sslocal log ---\n%s" % safe_log(client_log), flush=True)
    finally:
        for proc, stream in zip(procs, streams):
            stop_process(proc, stream)
        for path in (server_cfg, client_cfg):
            try:
                path.unlink()
            except OSError:
                pass


def main():
    if not (SERVER.is_file() and CLIENT.is_file()):
        print("ssserver and sslocal must be in this directory", file=sys.stderr)
        return 2
    for binary in (SERVER, CLIENT):
        digest = hashlib.sha256(binary.read_bytes()).hexdigest()
        print("BINARY %s sha256=%s" % (binary.name, digest))
    print("HOST python=%s kernel=%s" % (sys.version.split()[0], os.uname().release))

    tcp_server = TCPServer((LOOPBACK, 0), TCPEcho)
    udp_server = UDPServer((LOOPBACK, 0), UDPEcho)
    tcp_thread = threading.Thread(target=tcp_server.serve_forever, daemon=True)
    udp_thread = threading.Thread(target=udp_server.serve_forever, daemon=True)
    tcp_thread.start()
    udp_thread.start()
    try:
        for method in METHODS:
            run_method(method, tcp_server.server_address[1], udp_server.server_address[1])
    finally:
        tcp_server.shutdown()
        udp_server.shutdown()
        tcp_server.server_close()
        udp_server.server_close()

    if FAILURES:
        print("FAILED methods: %s" % ", ".join(FAILURES))
        return 1
    print("ALL PASS: %d methods, TCP and UDP" % len(METHODS))
    return 0


if __name__ == "__main__":
    sys.exit(main())
