#!/usr/bin/env python3
"""Build the self-use DSM 7 package-integration probe without external packagers."""

from __future__ import annotations

import gzip
import hashlib
import io
import os
from pathlib import Path
import shutil
import subprocess
import sys
import tarfile

import generate_icons

ROOT = Path(__file__).resolve().parents[1]
PKG = "ShadowsocksRust"
VERSION = "0.1.0-0004"
ARCH = "rtd1296"
BUILD = ROOT / ".build" / "probe"
DIST = ROOT / "dist"
EPOCH = int(os.environ.get("SOURCE_DATE_EPOCH", "1798243200"))


def run_go_build(output: Path):
    env = os.environ.copy()
    env.update({"CGO_ENABLED": "0", "GOOS": "linux", "GOARCH": "arm64"})
    go = shutil.which("go") or r"C:\Program Files\Go\bin\go.exe"
    ldflags = "-s -w -X main.version=" + VERSION
    subprocess.run(
        [go, "build", "-trimpath", "-buildvcs=false", "-ldflags=" + ldflags, "-o", str(output), "./cmd/ssprobe"],
        cwd=str(ROOT / "src"), env=env, check=True,
    )


def mode_for(arcname: str, is_dir: bool) -> int:
    if is_dir:
        return 0o755
    if arcname in ("bin/ssprobe", "ui/cgi/status.cgi"):
        return 0o755
    if arcname.startswith("scripts/"):
        return 0o755
    return 0o644


def add_tree(tar: tarfile.TarFile, disk: Path, arcname: str):
    is_dir = disk.is_dir()
    info = tar.gettarinfo(str(disk), arcname=arcname)
    info.uid = 0
    info.gid = 0
    info.uname = "root"
    info.gname = "root"
    info.mtime = EPOCH
    info.mode = mode_for(arcname, is_dir)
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
        "conf", "conf/privilege", "scripts",
    ]
    entries += ["scripts/" + p.name for p in sorted((root / "scripts").iterdir(), key=lambda p: p.name)]
    entries += ["package.tgz"]
    with tarfile.open(output, "w", format=tarfile.GNU_FORMAT) as tar:
        for arcname in entries:
            add_tree(tar, root / arcname, arcname)
    return entries


def validate(spk: Path):
    expected_outer = {
        "INFO", "PACKAGE_ICON.PNG", "PACKAGE_ICON_256.PNG", "package.tgz",
        "conf", "conf/privilege", "scripts", "scripts/preinst", "scripts/postinst",
        "scripts/preuninst", "scripts/postuninst", "scripts/preupgrade",
        "scripts/postupgrade", "scripts/start-stop-status",
    }
    with tarfile.open(spk, "r:") as tar:
        names = tar.getnames()
        assert set(names) == expected_outer, (set(names) ^ expected_outer)
        assert all(not name.startswith(("/", "./")) for name in names)
        for name in ("scripts/start-stop-status", "scripts/postinst"):
            assert tar.getmember(name).mode == 0o755
        package = tar.extractfile("package.tgz").read()
    with tarfile.open(fileobj=io.BytesIO(package), mode="r:gz") as tar:
        names = tar.getnames()
        for required in (
            "bin", "bin/ssprobe", "ui", "ui/config", "ui/index.html",
            "ui/cgi", "ui/cgi/status.cgi", "ui/images/icon_16.png",
            "ui/images/icon_72.png", "ui/images/icon_256.png",
        ):
            assert required in names, "missing payload entry: " + required
        for name in ("bin/ssprobe", "ui/cgi/status.cgi"):
            member = tar.getmember(name)
            assert member.mode == 0o755, (name, oct(member.mode))
            data = tar.extractfile(name).read()
            assert data[:4] == b"\x7fELF" and data[4] == 2 and int.from_bytes(data[18:20], "little") == 183
        assert all(not name.startswith(("/", "./")) for name in names)
    return names


def main():
    generate_icons.generate()
    if BUILD.exists():
        shutil.rmtree(BUILD)
    DIST.mkdir(exist_ok=True)
    payload = BUILD / "payload"
    root = BUILD / "spk-root"
    (payload / "bin").mkdir(parents=True)
    (payload / "ui" / "cgi").mkdir(parents=True)
    (root / "conf").mkdir(parents=True)
    (root / "scripts").mkdir(parents=True)

    compiled = BUILD / "ssprobe"
    run_go_build(compiled)
    shutil.copy2(compiled, payload / "bin" / "ssprobe")
    shutil.copy2(compiled, payload / "ui" / "cgi" / "status.cgi")
    shutil.copytree(ROOT / "probe" / "ui", payload / "ui", dirs_exist_ok=True)
    assert (payload / "ui" / "cgi" / "status.cgi").stat().st_size == compiled.stat().st_size

    package_tgz = BUILD / "package.tgz"
    payload_names = build_payload(payload, package_tgz)

    shutil.copy2(ROOT / "probe" / "INFO", root / "INFO")
    shutil.copy2(ROOT / "probe" / "ui" / "images" / "icon_72.png", root / "PACKAGE_ICON.PNG")
    shutil.copy2(ROOT / "probe" / "ui" / "images" / "icon_256.png", root / "PACKAGE_ICON_256.PNG")
    shutil.copy2(ROOT / "probe" / "conf" / "privilege", root / "conf" / "privilege")
    for script in (ROOT / "probe" / "scripts").iterdir():
        shutil.copy2(script, root / "scripts" / script.name)
    shutil.copy2(package_tgz, root / "package.tgz")

    output = DIST / ("%s_%s-%s.spk" % (PKG, ARCH, VERSION))
    outer_names = build_spk(root, output)
    payload_names = validate(output)
    digest = hashlib.sha256(output.read_bytes()).hexdigest()
    checksum_file = output.with_suffix(output.suffix + ".sha256")
    checksum_file.write_text("%s  %s\n" % (digest, output.name), encoding="ascii")
    print("SPK:", output)
    print("SHA256:", digest)
    print("SIZE:", output.stat().st_size)
    print("OUTER:", ", ".join(outer_names))
    print("PAYLOAD:", ", ".join(payload_names))


if __name__ == "__main__":
    try:
        main()
    except subprocess.CalledProcessError as exc:
        print("build command failed: %r" % (exc,), file=sys.stderr)
        sys.exit(1)
