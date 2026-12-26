# Vendored binaries

## shadowsocks-rust v1.25.0

Target: `aarch64-unknown-linux-musl`

Directory: `vendor/shadowsocks/v1.25.0/aarch64-unknown-linux-musl/`

| File | Size | SHA-256 | Used by |
| --- | ---: | --- | --- |
| `ssserver` | 8,335,920 | `9a836be84d6dbacfe727dd22ea6b3e169b633568bb9e27171e1eba625ae1655f` | `build/build_package.py`; packaged as `/bin/ssserver` |
| `sslocal` | 9,999,088 | `25767d90f77346315bdcc5f243138f7e1824e600e9f3006c99af0e866f93498f` | Test-only client for TCP/UDP end-to-end checks; not packaged |

The original supplied bundle also contained `ssmanager`, `ssservice`, and `ssurl`.
Those tools are not used by this package and were removed during workspace cleanup.
The original `shadowsocks-v1.25.0.aarch64-unknown-linux-musl` directory was removed
after moving the two files above.

If either file is missing, `build/build_package.py` automatically downloads
`shadowsocks-<tag>.aarch64-unknown-linux-musl.tar.xz` from the official GitHub
Releases page, verifies the release `.sha256`, and extracts only `ssserver` and
`sslocal`. The default is the pinned, tested `v1.25.0` (with fixed archive and
binary checksums); `--latest` explicitly selects the latest release. Direct
GitHub access is tried first; on failure the script retries via the local HTTP
proxy `127.0.0.1:7890` (override with `SS_RUST_PROXY`, or set it to `off`).

Upstream: <https://github.com/shadowsocks/shadowsocks-rust> · MIT License.
The license text distributed with the package is
`app/LICENSE.shadowsocks-rust.txt`.
