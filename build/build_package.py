#!/usr/bin/env python3
"""Build the final self-use ShadowsocksRust DSM package from this workspace."""

from __future__ import annotations

import argparse
from dataclasses import dataclass
import gzip
import hashlib
import io
import os
from pathlib import Path
import re
import shutil
import subprocess
import sys
import tarfile
import tempfile
from urllib.error import URLError
from urllib.request import ProxyHandler, Request, build_opener, urlopen

import generate_icons

ROOT = Path(__file__).resolve().parents[1]
PKG = "ShadowsocksRust"
VERSION = "1.0.0-0011"
UPSTREAM_VERSION = "1.25.0"
UPSTREAM_SHA256 = "9a836be84d6dbacfe727dd22ea6b3e169b633568bb9e27171e1eba625ae1655f"
UPSTREAM_SSLOCAL_SHA256 = "25767d90f77346315bdcc5f243138f7e1824e600e9f3006c99af0e866f93498f"
UPSTREAM_ARCHIVE_SHA256 = "2c24915b56a05effdab5898848bacfbcb625bc277b18febafc7a3aa45f87f3b0"
UPSTREAM_TARGET = "aarch64-unknown-linux-musl"
UPSTREAM_RELEASES_URL = "https://github.com/shadowsocks/shadowsocks-rust/releases"
ARCH = "rtd1296"
DIST = ROOT / "dist"
BUILD = ROOT / ".build" / "package"
EPOCH = int(os.environ.get("SOURCE_DATE_EPOCH", "1798243200"))
VENDOR_ROOT = ROOT / "vendor" / "shadowsocks"
DEFAULT_LOCAL_PROXY = "http://127.0.0.1:7890"


@dataclass(frozen=True)
class Upstream:
    version: str
    vendor_dir: Path
    server_sha256: str


def sha256_file(path: Path) -> str:
    digest = hashlib.sha256()
    with path.open("rb") as handle:
        for chunk in iter(lambda: handle.read(1024 * 1024), b""):
            digest.update(chunk)
    return digest.hexdigest()


def download_text(url: str, timeout: int = 60) -> str:
    request = Request(url, headers={"User-Agent": "DSM-ShadowsocksRust-build/1.0"})
    with open_github(request, timeout=timeout) as response:
        return response.read().decode("utf-8")


def download_file(url: str, destination: Path, timeout: int = 120):
    request = Request(url, headers={"User-Agent": "DSM-ShadowsocksRust-build/1.0"})
    with open_github(request, timeout=timeout) as response, destination.open("wb") as handle:
        while True:
            chunk = response.read(1024 * 1024)
            if not chunk:
                break
            handle.write(chunk)


def latest_upstream_tag() -> str:
    request = Request(
        UPSTREAM_RELEASES_URL + "/latest",
        headers={"User-Agent": "DSM-ShadowsocksRust-build/1.0"},
    )
    with open_github(request, timeout=60) as response:
        final_url = response.geturl()
    match = re.search(r"/releases/tag/([^/?#]+)$", final_url)
    if not match:
        raise RuntimeError("could not resolve the latest upstream release tag from " + final_url)
    tag = match.group(1)
    if not re.fullmatch(r"v?[0-9A-Za-z._-]+", tag):
        raise RuntimeError("unexpected upstream release tag: " + tag)
    return tag


def local_proxy_url():
    raw = os.environ.get("SS_RUST_PROXY", DEFAULT_LOCAL_PROXY).strip()
    if raw.lower() in ("", "0", "off", "none"):
        return None
    return raw if "://" in raw else "http://" + raw


def open_github(request: Request, timeout: int):
    """Open an official GitHub release URL; fall back to the local proxy."""
    try:
        return urlopen(request, timeout=timeout)
    except (URLError, OSError) as direct_error:
        proxy = local_proxy_url()
        if not proxy:
            raise
        print(
            "Direct GitHub request failed (%s); retrying via local proxy %s"
            % (direct_error, proxy),
            file=sys.stderr,
            flush=True,
        )
        try:
            return build_opener(ProxyHandler({"http": proxy, "https": proxy})).open(
                request, timeout=timeout
            )
        except Exception as proxy_error:
            raise RuntimeError(
                "GitHub request failed via direct connection (%s) and local proxy %s (%s)"
                % (direct_error, proxy, proxy_error)
            ) from proxy_error


def download_upstream_release(tag: str, destination: Path, pinned: bool):
    archive_name = "shadowsocks-%s.%s.tar.xz" % (tag, UPSTREAM_TARGET)
    archive_url = "%s/download/%s/%s" % (UPSTREAM_RELEASES_URL, tag, archive_name)
    print("Vendor binary missing; downloading " + archive_url, flush=True)
    checksum_text = download_text(archive_url + ".sha256").strip()
    checksum_parts = checksum_text.split()
    if not checksum_parts or not re.fullmatch(r"[0-9a-fA-F]{64}", checksum_parts[0]):
        raise RuntimeError("invalid SHA-256 file from upstream: " + archive_url + ".sha256")
    expected_archive = checksum_parts[0].lower()
    if pinned and expected_archive != UPSTREAM_ARCHIVE_SHA256:
        raise RuntimeError(
            "pinned upstream archive checksum changed: " + expected_archive
        )

    with tempfile.TemporaryDirectory(prefix="ssrust-upstream-") as temp_dir:
        archive_path = Path(temp_dir) / archive_name
        download_file(archive_url, archive_path)
        actual_archive = sha256_file(archive_path)
        if actual_archive != expected_archive:
            raise RuntimeError(
                "upstream archive SHA-256 mismatch: got %s, expected %s"
                % (actual_archive, expected_archive)
            )
        destination.mkdir(parents=True, exist_ok=True)
        with tarfile.open(archive_path, mode="r:xz") as archive:
            for name in ("ssserver", "sslocal"):
                try:
                    member = archive.getmember(name)
                except KeyError as exc:
                    raise RuntimeError("upstream archive is missing " + name) from exc
                if not member.isfile():
                    raise RuntimeError("upstream archive entry is not a regular file: " + name)
                handle = archive.extractfile(member)
                if handle is None:
                    raise RuntimeError("could not read upstream archive entry: " + name)
                data = handle.read(101 * 1024 * 1024)
                if len(data) > 100 * 1024 * 1024:
                    raise RuntimeError("upstream binary is unexpectedly large: " + name)
                if len(data) < 20 or data[:4] != b"\x7fELF" or data[4] != 2 or int.from_bytes(data[18:20], "little") != 183:
                    raise RuntimeError("upstream binary is not a 64-bit AArch64 ELF: " + name)
                data_sha = hashlib.sha256(data).hexdigest()
                if pinned:
                    expected_binary = UPSTREAM_SHA256 if name == "ssserver" else UPSTREAM_SSLOCAL_SHA256
                    if data_sha != expected_binary:
                        raise RuntimeError(
                            "pinned upstream %s SHA-256 changed: %s" % (name, data_sha)
                        )
                target = destination / name
                if target.exists() and sha256_file(target) != data_sha:
                    raise RuntimeError("refusing to overwrite mismatched existing file: " + str(target))
                if target.exists():
                    continue
                temp_path = destination / (name + ".partial")
                try:
                    temp_path.write_bytes(data)
                    os.chmod(temp_path, 0o755)
                    os.replace(temp_path, target)
                finally:
                    if temp_path.exists():
                        temp_path.unlink()
    print("Downloaded and verified upstream " + tag, flush=True)


def ensure_upstream(latest: bool = False) -> Upstream:
    tag = latest_upstream_tag() if latest else "v" + UPSTREAM_VERSION
    pinned = tag == "v" + UPSTREAM_VERSION
    destination = VENDOR_ROOT / tag / UPSTREAM_TARGET
    server = destination / "ssserver"
    local_client = destination / "sslocal"
    if not latest and server.is_file() and sha256_file(server) != UPSTREAM_SHA256:
        raise RuntimeError(
            "local vendor ssserver SHA-256 does not match the pinned tested binary: " + str(server)
        )
    if not latest and local_client.is_file() and sha256_file(local_client) != UPSTREAM_SSLOCAL_SHA256:
        raise RuntimeError(
            "local vendor sslocal SHA-256 does not match the pinned tested binary: " + str(local_client)
        )
    if not server.is_file() or not local_client.is_file():
        if not pinned:
            print(
                "WARNING: using the latest upstream release %s; this version has not been "
                "tested on the DS218play by this package." % tag,
                file=sys.stderr,
                flush=True,
            )
        download_upstream_release(tag, destination, pinned)
    server_sha = sha256_file(server)
    if pinned and server_sha != UPSTREAM_SHA256:
        raise RuntimeError("downloaded ssserver SHA-256 mismatch: " + server_sha)
    version = tag[1:] if tag.startswith("v") else tag
    return Upstream(version=version, vendor_dir=destination, server_sha256=server_sha)


def run_go_build(output: Path, package: str, ldflags: str):
    env = os.environ.copy()
    env.update({"CGO_ENABLED": "0", "GOOS": "linux", "GOARCH": "arm64"})
    go = shutil.which("go") or r"C:\Program Files\Go\bin\go.exe"
    subprocess.run(
        [go, "build", "-trimpath", "-buildvcs=false", "-ldflags=" + ldflags, "-o", str(output), package],
        cwd=str(ROOT / "src"), env=env, check=True,
    )


def mode_for(arcname: str, is_dir: bool) -> int:
    if is_dir:
        return 0o755
    if arcname in ("bin/ssctl", "bin/ssserver", "ui/cgi/api.cgi"):
        return 0o755
    if arcname.startswith("scripts/"):
        return 0o755
    return 0o644


def tar_info(tar: tarfile.TarFile, disk: Path, arcname: str) -> tarfile.TarInfo:
    is_dir = disk.is_dir()
    info = tar.gettarinfo(str(disk), arcname=arcname)
    info.uid = 0
    info.gid = 0
    info.uname = "root"
    info.gname = "root"
    info.mtime = EPOCH
    info.mode = mode_for(arcname, is_dir)
    return info


def add_tree(tar: tarfile.TarFile, disk: Path, arcname: str):
    is_dir = disk.is_dir()
    info = tar_info(tar, disk, arcname)
    if is_dir:
        tar.addfile(info)
        for child in sorted(disk.iterdir(), key=lambda p: p.name):
            add_tree(tar, child, arcname + "/" + child.name)
        return
    with disk.open("rb") as handle:
        tar.addfile(info, handle)


def build_payload(payload: Path, output: Path):
    names = []
    for child in sorted(payload.iterdir(), key=lambda p: p.name):
        for path in sorted([child] + list(child.rglob("*")), key=lambda p: str(p)):
            names.append(path.relative_to(payload).as_posix())
    with output.open("wb") as raw:
        with gzip.GzipFile(filename="", mode="wb", fileobj=raw, mtime=0, compresslevel=9) as gz:
            with tarfile.open(fileobj=gz, mode="w", format=tarfile.GNU_FORMAT) as tar:
                for child in sorted(payload.iterdir(), key=lambda p: p.name):
                    add_tree(tar, child, child.name)
    return names


def build_spk(root: Path, output: Path):
    entries = [
        "INFO", "PACKAGE_ICON.PNG", "PACKAGE_ICON_256.PNG",
        "conf", "conf/privilege", "conf/resource", "scripts",
    ]
    entries += ["scripts/" + p.name for p in sorted((root / "scripts").iterdir(), key=lambda p: p.name)]
    entries += ["package.tgz"]
    with tarfile.open(output, "w", format=tarfile.GNU_FORMAT) as tar:
        for arcname in entries:
            add_tree(tar, root / arcname, arcname)
    return entries


def validate(spk: Path, payload_names: list[str], upstream: Upstream):
    expected_outer = {
        "INFO", "PACKAGE_ICON.PNG", "PACKAGE_ICON_256.PNG", "package.tgz",
        "conf", "conf/privilege", "conf/resource", "scripts", "scripts/preinst", "scripts/postinst",
        "scripts/preuninst", "scripts/postuninst", "scripts/preupgrade",
        "scripts/postupgrade", "scripts/start-stop-status",
    }
    with tarfile.open(spk, "r:") as tar:
        names = tar.getnames()
        assert set(names) == expected_outer, (set(names) ^ expected_outer)
        assert all(not name.startswith(("/", "./")) for name in names)
        for name in ("scripts/start-stop-status", "scripts/postinst", "scripts/preuninst"):
            assert tar.getmember(name).mode == 0o755, name
        info = tar.extractfile("INFO").read().decode("utf-8")
        assert 'version="%s"' % VERSION in info and 'arch="%s"' % ARCH in info
        resource = tar.extractfile("conf/resource").read().decode("utf-8")
        assert '"port-config"' in resource and '"systemd-unit"' in resource
        assert 'port_conf/ShadowsocksRust.sc' in resource
        package = tar.extractfile("package.tgz").read()
    with tarfile.open(fileobj=io.BytesIO(package), mode="r:gz") as tar:
        names = tar.getnames()
        required = [
            "bin/ssctl", "bin/ssserver", "ui/cgi/api.cgi", "ui/config",
            "ui/index.html", "ui/app.css", "ui/app.js", "ui/vendor/qrcode.js",
            "ui/dsm-wrapper.js",
            "ui/images/icon_64.png", "ui/images/icon_256.png",
            "port_conf/ShadowsocksRust.sc",
            "share/LICENSE.shadowsocks-rust.txt", "share/THIRD_PARTY_NOTICES.md",
        ]
        for item in required:
            assert item in names, "missing payload entry: " + item
        for name in ("bin/ssctl", "bin/ssserver", "ui/cgi/api.cgi"):
            member = tar.getmember(name)
            assert member.mode == 0o755, (name, oct(member.mode))
            data = tar.extractfile(name).read()
            assert data[:4] == b"\x7fELF" and data[4] == 2 and int.from_bytes(data[18:20], "little") == 183
            if name == "bin/ssserver":
                assert hashlib.sha256(data).hexdigest() == upstream.server_sha256
        index_html = tar.extractfile("ui/index.html").read().decode("utf-8")
        wrapper = tar.extractfile("ui/dsm-wrapper.js").read().decode("utf-8")
        assert "app.css?v=" + VERSION in index_html
        assert "app.js?v=" + VERSION in index_html
        assert "encodeURIComponent('" + VERSION + "')" in wrapper and "new Date().getTime()" in wrapper
        assert "__APP_VERSION__" not in index_html and "__APP_VERSION__" not in wrapper
        service = tar.extractfile("port_conf/ShadowsocksRust.sc").read().decode("utf-8")
        assert '[shadowsocksrust]' in service and 'dst.ports="8388/tcp,udp"' in service
        assert all(not name.startswith(("/", "./")) for name in names)
    assert set(payload_names) == set(names), "payload manifest mismatch"


def main(args: argparse.Namespace):
    upstream = ensure_upstream(latest=args.latest)
    generate_icons.generate()
    if BUILD.exists():
        shutil.rmtree(BUILD)
    DIST.mkdir(exist_ok=True)
    BUILD.mkdir(parents=True)
    payload = BUILD / "payload"
    root = BUILD / "spk-root"
    (payload / "bin").mkdir(parents=True)
    (payload / "ui" / "cgi").mkdir(parents=True)
    (payload / "share").mkdir(parents=True)
    (root / "conf").mkdir(parents=True)
    (root / "scripts").mkdir(parents=True)

    ssctl_bin = BUILD / "ssctl"
    ssweb_bin = BUILD / "ssweb"
    ldflags = "-s -w -X main.version=%s -X main.upstreamVersion=%s" % (VERSION, upstream.version)
    run_go_build(ssctl_bin, "./cmd/ssctl", ldflags)
    run_go_build(ssweb_bin, "./cmd/ssweb", ldflags)
    shutil.copy2(ssctl_bin, payload / "bin" / "ssctl")
    shutil.copy2(ssweb_bin, payload / "ui" / "cgi" / "api.cgi")

    vendor_server = upstream.vendor_dir / "ssserver"
    vendor_data = vendor_server.read_bytes()
    actual = hashlib.sha256(vendor_data).hexdigest()
    if actual != upstream.server_sha256:
        raise RuntimeError("upstream ssserver SHA-256 changed: " + actual)
    (payload / "bin" / "ssserver").write_bytes(vendor_data)

    shutil.copytree(ROOT / "app" / "ui", payload / "ui", dirs_exist_ok=True)
    for name in ("index.html", "dsm-wrapper.js"):
        target = payload / "ui" / name
        text = target.read_text(encoding="utf-8")
        if "__APP_VERSION__" not in text:
            raise RuntimeError("missing app-version placeholder in " + name)
        target.write_text(text.replace("__APP_VERSION__", VERSION), encoding="utf-8")
    shutil.copytree(ROOT / "app" / "port_conf", payload / "port_conf", dirs_exist_ok=True)
    shutil.copy2(ROOT / "app" / "LICENSE.shadowsocks-rust.txt", payload / "share" / "LICENSE.shadowsocks-rust.txt")
    shutil.copy2(ROOT / "app" / "THIRD_PARTY_NOTICES.md", payload / "share" / "THIRD_PARTY_NOTICES.md")
    package_tgz = BUILD / "package.tgz"
    payload_names = build_payload(payload, package_tgz)

    shutil.copy2(ROOT / "app" / "INFO", root / "INFO")
    shutil.copy2(ROOT / "app" / "ui" / "images" / "icon_72.png", root / "PACKAGE_ICON.PNG")
    shutil.copy2(ROOT / "app" / "ui" / "images" / "icon_256.png", root / "PACKAGE_ICON_256.PNG")
    shutil.copy2(ROOT / "app" / "conf" / "privilege", root / "conf" / "privilege")
    shutil.copy2(ROOT / "app" / "conf" / "resource", root / "conf" / "resource")
    for script in (ROOT / "app" / "scripts").iterdir():
        shutil.copy2(script, root / "scripts" / script.name)
    shutil.copy2(package_tgz, root / "package.tgz")

    output = DIST / ("%s_%s-%s.spk" % (PKG, ARCH, VERSION))
    outer_names = build_spk(root, output)
    validate(output, payload_names, upstream)
    digest = hashlib.sha256(output.read_bytes()).hexdigest()
    checksum_file = output.with_suffix(output.suffix + ".sha256")
    checksum_file.write_text("%s  %s\n" % (digest, output.name), encoding="ascii")
    print("SPK:", output)
    print("SHA256:", digest)
    print("SIZE:", output.stat().st_size)
    print("OUTER:", ", ".join(outer_names))
    print("PAYLOAD_COUNT:", len(payload_names))
    print("UPSTREAM: v%s ssserver_sha256=%s" % (upstream.version, upstream.server_sha256))


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description="Build the ShadowsocksRust DSM package.")
    parser.add_argument(
        "--latest",
        action="store_true",
        help="resolve the latest upstream release when selecting/downloading ssserver",
    )
    try:
        main(parser.parse_args())
    except subprocess.CalledProcessError as exc:
        print("build command failed: %r" % (exc,), file=sys.stderr)
        sys.exit(1)
