# DSM Shadowsocks-Rust 套件开发说明

- 文档版本：1.0.10（移除个人标识和真实地址，应用命名空间中性化；交付构建 1.0.0-0011）
- 日期：2026-12-26
- 目标设备：Synology DS218play
- 目标系统：DSM 7.x（最低 7.0；当前实机为 7.4.1-90080，smallfix 2）
- 输入文件：`vendor/shadowsocks/v1.25.0/aarch64-unknown-linux-musl/` 中的 `ssserver`（构建必需）和 `sslocal`（仅端到端测试客户端）
- 上游许可证：shadowsocks-rust v1.25.0，MIT License
- 文档性质：需求范围、技术方案和验收依据；最终实现状态见 3.5 节，不代表全部 DSM 7.x 已通过

## 1. 结论摘要

开发一个可由 Package Center 安装的原生 DSM 7 套件，以包用户身份运行随附的
`ssserver`，提供一个 Shadowsocks 服务实例，并在 DSM 桌面提供管理窗口。

核心决策如下：

| 主题 | 决策 |
| --- | --- |
| 套件架构 | `arch="rtd1296"`，不是 `aarch64` 或 `armv8` |
| 最低系统 | DSM 7.0，`os_min_ver="7.0-40000"`；实际测试记录单列 |
| 分发方式 | 仅自用，通过 Package Center“手动安装”安装；不提交商店发布或审核，不做商店签名 |
| 上游许可证 | shadowsocks-rust v1.25.0 为 MIT License，套件随附其许可证与版权声明 |
| 界面语言 | 仅简体中文，不做语言切换或英文回退 |
| 运行身份 | 全程使用包用户，不请求 root、SUID 或 Linux capabilities |
| 代理程序 | 只随套件交付提供的 `ssserver`；`sslocal`、`ssmanager`、`ssservice`、`ssurl` 不进入运行载荷 |
| 管理入口 | DSM 桌面快捷方式和原生窗口，复用 DSM 登录会话；不另开管理用 TCP 端口 |
| 控制面 | 一个静态编译的控制进程持有配置和子进程，CGI 仅作受认证的请求适配层 |
| 配置生效 | 服务端校验后原子写入；运行中应用失败时恢复上一份可用配置 |
| 默认状态 | 安装后未配置、代理未启用；没有默认密码，不自动开始代理 |
| 防火墙 | 不自动修改 DSM 防火墙或路由器端口转发；由管理员按需放行 |
| 数据统计 | v1 不展示流量、连接数等未经可靠采集的指标 |
| 卸载行为 | 默认清除套件自己的配置、日志、运行状态及分享链接，不保留密钥 |

## 2. 目标、范围与不做项

### 2.1 目标

1. 管理员能在 DSM 7 的桌面中打开套件窗口，完成首次配置、查看真实状态并启停服务。
2. Shadowsocks 客户端能通过 NAS 的 TCP/UDP 端口代理流量；配置在重启后保留。
3. Package Center 的安装、启动、停止、升级和卸载行为明确、可重复且不破坏他人数据。
4. 非管理员不能读取密码或修改配置；密码不出现在日志、URL、命令行参数和普通状态响应中。
5. 套件能在 DS218play 上稳定、低开销运行，不依赖 Docker、Python、PHP 或 Node.js。设备标称
   1 GB 内存，实机 `MemTotal` 约为 644 MiB，资源预算须按实际可用量验证。

### 2.2 v1 功能范围

- 单一 Shadowsocks 服务：一个监听地址、一个端口、一种加密方法、一个密码。
- 默认同时监听 TCP 和 UDP，可选只监听其中一种。
- 在 DSM 桌面应用中查看包状态、代理状态、监听设置和最近错误。
- 保存配置、启用/停用代理、重启代理、重置密码、查看二维码或 `ss://` 分享链接。
- 查看最近的脱敏运行日志，清空日志。
- 仅提供简体中文界面；使用 DSM 已有字体和本地静态资源，不访问 CDN。
- 升级时保留配置；卸载时删除套件自己的配置、日志和运行文件。
- 管理权限仅授予 DSM 本地 `administrators` 账号；域/LDAP 管理员不在 v1 授权范围内。

v1 不包含：多用户/多端口、订阅管理、`ssmanager` 管理 API、SIP003 插件、透明代理、TUN、
本地 SOCKS 代理、ACL/分流规则、自动修改系统网络、DDNS、端口转发、自动更新、遥测、流量统计
和面向普通 DSM 用户的受限管理界面。`2022-blake3-*` 加密族放到后续版本，因为它需要独立的
密钥格式校验和客户端兼容性验证，不能把普通口令直接当作该族的 PSK。

## 3. 目标平台与输入文件

### 3.1 平台事实与结论

**RTD1296 可以运行 AArch64 程序，DS218play 上可以运行随附的 AArch64 版本。** RTD1296
是 64 位 ARMv8 处理器；DS218play 的 DSM 用户态为 64 位（设备上的 `uname -m` 为
`aarch64`），SynoCommunity 的构建系统也把 `rtd1296` 归入 `ARMv8_ARCHS`，其通用构建架构为
`aarch64`。DSM 7 的 aarch64 套件已有在 DS218play 上运行的记录。

这里有两个不同层面的标识：

- `INFO` 的 `arch="rtd1296"` 是给 Package Center 判断套件可用于哪些群晖平台的**套件平台名**，
  不能写成 `aarch64`。
- 套件内部的程序可以使用 **AArch64 指令集**。RTD1296 与 aarch64 不是互相排斥的关系。

已只读检查随附的全部 5 个文件：它们都是 ELF64、`e_machine=0xA7 (AArch64)` 的可执行文件，
没有程序解释器和动态段，属于静态链接，不依赖 DSM 的 glibc。2026-12-26 已把其中
`ssserver` 和测试客户端 `sslocal` 放到实机运行，版本输出均为 `shadowsocks 1.25.0`，并在
DSM 7.4.1 上通过回环 TCP/UDP 互操作测试，详见 3.3 节。这里的已验证事实仅针对随附二进制
和该 DSM 版本，不代表整个套件或 DSM 7.0 已通过验证。

### 3.2 输入盘点

原始分发包为用户提供的 `shadowsocks-v1.25.0.aarch64-unknown-linux-musl`，其中有 5 个
可执行文件，没有源码、安装脚本或既有套件。整理后已把构建必需项与测试夹具移动到版本化目录
`vendor/shadowsocks/v1.25.0/aarch64-unknown-linux-musl/`；未使用的 `ssmanager`、
`ssservice`、`ssurl` 和原始下载目录已移除。已确认上游 shadowsocks-rust v1.25.0 使用
MIT License：

| 文件 | v1 处理方式 | 原因 |
| --- | --- | --- |
| `ssserver` | 纳入运行载荷 | 提供 Shadowsocks 服务端 |
| `sslocal` | 不纳入运行载荷，保留在 vendor 目录作端到端测试客户端 | NAS 套件只做服务端 |
| `ssmanager` | 不纳入 | 会引入另一套管理面和生命周期模型 |
| `ssservice` | 不纳入 | 由本套件的控制进程和 DSM 生命周期接管 |
| `ssurl` | 不纳入运行载荷 | 分享链接由控制层按固定格式生成并测试 |

不修改或覆盖二进制本体。构建脚本的 `VENDOR` 指向该版本化目录并记录
来源、SHA-256、文件类型、权限和实际版本输出。交付物附带上游项目的 MIT 许可证正文、
版权声明和来源说明；输入中缺少独立许可证文件，构建时从官方 v1.25.0 发布物补齐，不能重写
或删除上游声明。套件自写的控制层和脚本仅为自用交付，不并入上游二进制，也不把上游版权
声称为自写部分的版权。
升级 `ssserver` 必须是一次明确的代码变更：更新版本记录、重新做协议与兼容性测试，不在运行时
下载或替换二进制。

### 3.3 实机基线与已完成的验证（2026-12-26）

以下信息来自已授权的 DS218play 只读采集；原始日志保存在 `test-artifacts/`。

| 项目 | 实机结果 |
| --- | --- |
| 主机名 / 平台 | `DS218PLAY`；`/proc/syno_platform` 为 `REALTEK_RTD1296` |
| DSM | `productversion=7.4.1`，`buildnumber=90080`，`smallfixnumber=2`；内核 `4.4.302+ #90080` |
| 架构 | `uname -a` 含 `aarch64 GNU/Linux synology_rtd1296_ds218play`；`/proc/syno_cpu_arch` 报告 RTD1296、4 核 |
| 登录用户 | 本地管理员账号（用户名已脱敏），`uid=1026`，组为 `users`、`administrators` |
| 内存快照 | `MemTotal=659100 kB`（约 644 MiB）；采集时空闲 `MemAvailable=180956 kB` |
| 运行环境 | `/tmp` 是 `noexec` 的 tmpfs；可执行文件临时测试目录放在用户卷上的 home 下 |
| 现有服务 | 已安装包列表中没有 Shadowsocks；没有 `ssserver`/`sslocal` 进程；测试前 TCP/UDP 8388 未占用 |
| 常用工具 | `netstat`、`curl`、`wget`、`tar`、`gzip`、`sha256sum`、`flock`、`python3 3.8.15` 存在；`ss`、`getconf` 不存在 |
| 套件工具位置 | `/usr/syno/bin/synopkg` 存在但不在交互式 `PATH`；`/usr/syno/sbin/synouser`、`synogroup` 为 root 专用的 `0700` 文件 |
| 提权 | `sudo` 存在，但非交互测试要求密码，没有免密 sudo；`SYNOPKG_DSM_ARCH` 在普通 SSH 会话中为空，应由套件脚本环境提供 |

**随附二进制的实机回环结果**

把 `ssserver`、`sslocal` 复制到临时目录并设权限后，核对 SHA-256 与原始文件一致。运行
`tests/device/loopback_test.py`：`ssserver` 监听 NAS 的 `127.0.0.1` 临时端口，`sslocal`
作为本机 SOCKS5 客户端，测试脚本在同一台 NAS 上提供 TCP/UDP 回显目标并校验往返内容。
三种计划采用的 AEAD 加密均同时通过 TCP 和 UDP：

| 加密方法 | TCP | UDP | 测试时 `ssserver` RSS | 测试时 `sslocal` RSS |
| --- | --- | --- | --- | --- |
| `aes-256-gcm` | 通过 | 通过 | 约 4872 KiB | 约 5364 KiB |
| `aes-128-gcm` | 通过 | 通过 | 约 4996 KiB | 约 5368 KiB |
| `chacha20-ietf-poly1305` | 通过 | 通过 | 约 4936 KiB | 约 5372 KiB |

这是第一轮短时、单机、单客户端回环测试；不覆盖公网或跨机转发、并发和吞吐、TCP-only/
UDP-only 模式、IPv6 或进程重启。后续套件安装、Web 入口和权限检查见 3.4 节。`ssserver --help` 还列出了
`2022-blake3-*` 等算法，但本轮未测试，也不因此放宽 v1 的范围。测试结束已删除远端临时目录，
确认没有遗留的 `ssserver`/`sslocal` 进程或测试端口监听。

### 3.4 DSM 7 套件技术探针实机结果

技术探针的源码是 `src/cmd/ssprobe`、`src/internal/localauth`，DSM 元数据与脚本在 `probe/`，
由 `build/build_probe.py` 生成并校验归档。探针阶段最后使用的构建是
`dist/ShadowsocksRust_rtd1296-0.1.0-0004.spk`（已被 3.5 节的最终 v1 取代）。探针只验证套件接入、进程用户、权限与 DSM
Web 入口，**不包含 `ssserver`、不监听对外代理端口，不是最终功能套件**。探针阶段结束时曾保留
正在运行的 `ShadowsocksRust 0.1.0-0004` 供后续升级；该版本现已由 3.5 节的最终 v1 替换。

已实测的事实：

- 通过已授权的 SSH 连接，以 `sudo /usr/syno/bin/synopkg install <本地 SPK>` 完成本地手动安装。
  `INFO` 的 `package="ShadowsocksRust"`、`arch="rtd1296"`、`version="0.1.0-0004"` 被接受，
  `preinst`、`postinst` 均返回 0；这是命令行本地安装，不是商店发布，也没有实际点击 Package
  Center 图形界面观察未签名提示。
- 安装后创建包用户 `ShadowsocksRust`（实测 uid/gid `209603`，补充组 `synopkgs`/999）。
  `/var/packages/ShadowsocksRust/target` 指向 `/volume2/@appstore/ShadowsocksRust`，
  `var` 指向 `/volume2/@appdata/ShadowsocksRust`，`etc`、`home` 同理指向 `/volume2/@app*`。
  生命周期脚本和 Web CGI 实际有效 UID/GID 都是 `209603`；脚本收到的
  `SYNOPKG_DSM_ARCH=rtd1296`、`SYNOPKG_PKGVAR=/volume2/@appdata/ShadowsocksRust` 等变量已记录。
  `/usr/syno/bin/synopkg` 不在交互式 `PATH`，脚本和文档应使用绝对路径或包提供的位置。
- `synopkg start/stop` 可以启停探针；启动后控制进程以 uid `209603` 运行，PID 文件 `0600`、
  Unix 套接字 `0600`，所在 `run` 目录 `0700`。停止会关闭控制进程并清除 PID 与套接字；
  再次启动成功。重启过程中旧进程记录 `shutdown requested`/`stopped`，未见遗留测试进程。
- 从 `0001` 升级到 `0002`、从 `0003` 升级到 `0004` 成功，DSM 调用了 stop、preupgrade、
  preuninst、postuninst、preinst、postinst、postupgrade、start。旧进程优雅退出，升级后自动
  启动新版本；数据目录和日志保留，`preuninst` 在升级时收到 `SYNOPKG_PKG_STATUS=UPGRADE`。
  实测以权限不足的普通账号直接调用 `synopkg status` 时曾返回 stopped/263（failed to get
  unit status），同一状态下以 root 查询返回 running/0，PID、套接字和进程也都在运行。因此
  263 不能单独当作服务死亡证据；管理与验收应使用足够权限查询，应用内状态以控制 API 为准。
- 卸载时 DSM 删除 `/var/packages/ShadowsocksRust`、`@appstore` 条目、Web 链接和包进程，
  但**不会自动删除 `@appdata`、`@appconf`、`@apphome` 中的内容**，包用户也会保留。探针最初
  的 no-op 脚本导致日志残留；随后在 `preuninst` 中仅当 `SYNOPKG_PKG_STATUS=UNINSTALL` 时清空
  套件 `var` 下所有条目。再次卸载验证：三个 `@app*` 目录仍在但内容全部为空，没有遗留进程。
  因父目录为 root 所有，包用户无法删除这些空容器目录，这不是数据残留。
- 静态入口 `/webman/3rdparty/ShadowsocksRust/index.html` 经 DSM Nginx 返回 200。Nginx 把
  `.cgi` 交给 `synoscgi`；无 Cookie 请求 CGI 得到 `401` 和探针自己的 JSON 错误体；有登录
  Cookie 但缺 `X-Syno-Token` 时 DSM 网关返回 `403` DSM HTML，而不是应用 JSON。前端必须对
  非 JSON 的 401/403 页面按 HTTP 状态给出可理解提示。
- 经用户同意创建了临时本地测试管理员 `ssrusttest`（原管理员账号启用 OTP/FIDO，无法自动化
  完成二次验证）。Web 登录后调用 `/webman/login.cgi?enable_syno_token=yes` 取得会话绑定的
  `SynoToken`，再经请求头 `X-Syno-Token` 调 CGI，得到 200 JSON：
  `authenticated_user=ssrusttest`、`local_administrator=true`、CGI 的
  `effective_uid=209603`，且控制进程 `control_available=true`、uid 同样为 `209603`。
  这验证了包用户 CGI、`authenticate.cgi`、非 root 控制套接字和本地管理员授权的完整正路径。
- 同一临时账号从 `administrators` 组移除后，保持原登录会话再次调用 CGI 返回 HTTP 403，
  未返回配置或控制信息，验证了服务端授权检查；原管理员账号仍保留管理员组。随后已注销、删除
  临时账号及其 home，清理所有本地会话文件；管理员组最终只保留 `admin` 和原管理员账号。
- `SYNO.Core.Desktop.Initdata` 的实际响应包含
  `webman/3rdparty/ShadowsocksRust/.url` → `com.dsmssrust.ShadowsocksRust.Application`，
  `type:"url"`、`url:"3rdparty/ShadowsocksRust/index.html"`、`allUsers:false`，说明 DSM
  桌面已加载探针的启动配置；前端按上述 `login.cgi` → `X-Syno-Token` → CGI 流程工作。
  尚未在可视化浏览器中人工点击/截图确认弹窗外观，不能把初始化数据加载表述为完成视觉验收。

探针的原始测试摘要在 `test-artifacts/PROBE-REPORT.md`。以上结果只覆盖 DSM 7.4.1-90080
（smallfix 2），不覆盖最低版本 DSM 7.0，也不代表最终代理、配置回滚或长期稳定性已通过。

### 3.5 最终 v1 的实现与实机验收（`1.0.0-0002` 功能基线）

v1 已实现并完成 DSM 7.4.1 实机功能验收。验收时的构建产物是
`dist/ShadowsocksRust_rtd1296-1.0.0-0002.spk`，随后 `1.0.0-0003` 修复了启动入口 URL，
`1.0.0-0004` 改为 DSM 原生浮动窗口，`1.0.0-0005` 调整 DSM 风格界面与监听地址快捷项，
`1.0.0-0006` 为静态资源加入版本化缓存键，`1.0.0-0007` 参照 DSM 管理控制台重排为左侧
导航与右侧卡片工作区，`1.0.0-0009` 注册 DSM 防火墙内置应用程序，`1.0.0-0010` 修复点击
iframe 内部时的窗口置顶，`1.0.0-0011` 移除仓库和包内的个人标识并中性化应用命名空间
（见 3.6–3.15 节）。当前交付是
`dist/ShadowsocksRust_rtd1296-1.0.0-0011.spk`，由 `build/build_package.py` 从
`src/`、`app/` 和原始 `ssserver` 可执行文件构建。交付时 NAS 上安装的
`ShadowsocksRust 1.0.0-0011` 处于运行状态，保留了用户在界面中保存的配置（当前为
已启用、`::`、端口 18218、`chacha20-ietf-poly1305`、TCP+UDP）；测试数据、临时管理员
和测试凭据均已清除。

实现结构：

- `src/cmd/ssctl` 是包用户控制进程；`src/internal/control` 实现配置事务、`ssserver` 子进程
  监督、健康检查、自动重试、日志、分享链接和 Unix 套接字 HTTP API。
- `src/cmd/ssweb` 编译为 `ui/cgi/api.cgi`，负责 DSM 认证、本地管理员授权、请求方法/大小
  校验并通过套接字转发到 `ssctl`；它不持有配置、不直接启动代理。
- `src/internal/config` 保存版本化配置并校验端口、监听地址、密码、方法和模式；
  `src/internal/sslog` 实现有界轮转日志；`src/internal/localauth` 复用已验证的本地管理员判断。
- `app/ui/` 提供简体中文响应式管理页、本地 `qrcode.js`、无外部 CDN 的 CSS/JS 和本地图标。
  `app/scripts/` 控制包生命周期；包内 `share/` 附带 shadowsocks-rust 与二维码组件的许可证。

实机结果（除特别说明外均通过最终包的真实 CGI 或真实子进程完成）：

- 从技术探针 `0.1.0-0004` 升级到最终版本 `1.0.0-0001`、修正 CGI 请求读取后的
  `1.0.0-0002` 均成功，已有配置跨升级保留。`1.0.0-0002` 还通过了**全新安装→启动→卸载→再次
  全新安装→启动**：卸载后进程、`/var/packages` 条目、`@appstore`、Web 链接均消失，
  `@appdata`/`@appconf`/`@apphome` 仅余空目录；重新安装后为未配置且控制面正常。
- 配置保存为 `config/config.json`（`0600`），生成的 `ssserver.json`（`0600`）与
  `ssserver.pid` 只在运行时出现；`run`、`logs`、`config` 目录为包用户所有且 `0700`。
  `ssctl`、`ssserver`、CGI 的实际 UID/GID 均为 `209603`，无 root 或新增系统依赖。
- 通过实际管理的 `ssserver` 用随附 `sslocal` 经 NAS 局域网地址做端到端回环，验证了：
  `aes-256-gcm`（TCP+UDP，18388）、`chacha20-ietf-poly1305`（TCP+UDP，18389）、
  `aes-256-gcm` `tcp_only`（18391，只有 TCP 监听）和 `aes-128-gcm` `udp_only`（18392，
  只有 UDP 监听）。每种情况都完成对应协议的负载往返；TCP 和 UDP 的实现与配置字段已对齐。
- 运行中把端口/方法改为 18389/`chacha20-ietf-poly1305`：旧进程优雅退出，新 PID 启动，
  旧端口消失、新端口 TCP/UDP 可用；密码留空提交保持原密码。把端口改为被临时占用的
  18390 时返回明确的 `apply_failed_rolled_back`，配置恢复到 18389，重启旧服务并再次通过
  端到端测试；无效端口/cipher/短密码返回中文字段错误，运行中的服务不受影响。
- 强制结束受管的 `ssserver` 后自动重启为新的 PID，`failures` 增加，恢复后 TCP/UDP
  端到端仍通过。通过 API 停用后监听端口和子进程消失，但包控制面仍可用；再次启用恢复。
  通过 `synopkg stop` 停止套件后控制进程与子进程都停止，再 `start` 时两者按保存的
  `enabled=true` 自动恢复并再次通过端到端测试。
- 管理员持久会话完成真实浏览器同款令牌流程：`/webman/login.cgi?enable_syno_token=yes`
  → `X-Syno-Token` → `cgi/api.cgi`。验证了静态页/JS/CSS/本地二维码库/图标 HTTP 200、
  未登录 CGI 401 JSON、状态和配置读取不返回密码、中文字段校验错误、启用/停用、配置热切换、
  重启、分享链接（SIP002 形式，响应不落日志）、日志读取与清空。没有在服务日志或 API
  响应中发现密码；完整 `ss://` 链接仅在管理员主动请求的响应中出现。
- 同一临时管理员的会话在移出 `administrators` 后，对最终 CGI 的 GET 和 POST 都得到
  HTTP 403，未返回控制数据且代理保持运行。`SYNO.Core.Desktop.Initdata` 已加载最终版的
  `.url` 注册、标题、图标路径和 `allUsers:false`。临时管理员测试后已注销、删除账号及
  home，管理员组最终只保留 `admin` 和原管理员账号。
- 测试结束后清除了套件测试配置和日志，重新启动控制面；测试阶段的 v0002 状态为
  `configured=false`、`enabled=false`、`proxy.state=unconfigured`，没有代理监听端口。
  最终构建的完整记录和证据见 `test-artifacts/FINAL-REPORT.md`。

仍未验证：DSM 7.0 的实际安装运行；可视化浏览器中的人工点击、布局截图和实际手机扫码；
跨机器的公网/运营商/NAT 路径；IPv6 监听；整机重启后的恢复；长时间运行、并发压力与
资源基准。最终版在 **DSM 7.4.1-90080** 上通过的是上述功能与安全验收，不是对所有版本的
兼容性认证。整机重启后的自动恢复目前只由包启动脚本与控制进程启动路径的设计和包级
启停测试支撑，未做真实重启测试。

### 3.6 启动入口修复（`1.0.0-0003`）

`1.0.0-0002` 的桌面/`Initdata` 注册能被 DSM 读取，但 `app/ui/config` 中 `url` 写成了
`3rdparty/ShadowsocksRust/index.html`。实机点击套件中心的“打开”后 DSM 7.4.1 直接跳到
`/3rdparty/ShadowsocksRust/index.html`（HTTP 404）；实际静态目录仅在
`/webman/3rdparty/ShadowsocksRust/index.html`（HTTP 200）。这是启动配置路径写错，不是
套件服务或管理页面后端故障。

`1.0.0-0003` 把 `url` 改为 `webman/3rdparty/ShadowsocksRust/index.html`，并升级安装到实机。
升级后从 DSM 的静态入口读到的启动配置已经是新 URL，`/webman/3rdparty/...` 返回 200，
旧 `/3rdparty/...` 仍为 404；包状态为运行、`unconfigured`、未监听代理端口。临时安装目录已
删除，临时管理员未重建。修复后的启动入口已由用户界面路径验证；仍建议在 DSM 中关闭并
重新打开套件中心/刷新桌面后点击“打开”，避免浏览器保留旧的启动配置缓存。

### 3.7 原生 DSM 浮动窗口（`1.0.0-0004`）

`1.0.0-0003` 的 `type:"url"` 能打开正确页面，但 DSM 会在浏览器新标签页/页面展示，而不是
桌面内的应用窗体。`1.0.0-0004` 将 `ui/config` 改为
`dsm-wrapper.js` 节，并在 `ui/dsm-wrapper.js` 中用 `Ext.define` 注册：

- `com.dsmssrust.ShadowsocksRust.AppInstance` 继承 `SYNO.SDS.AppInstance`，
  `appWindowName` 指向 `com.dsmssrust.ShadowsocksRust.AppWindow`；
- `com.dsmssrust.ShadowsocksRust.AppWindow` 继承 `SYNO.SDS.AppWindow`，可缩放、最大化、最小化，
  初始 1120×760，最小 760×560；`xtype:"box"` 的 iframe 加载
  `/webman/3rdparty/ShadowsocksRust/index.html`；
- `INFO` 的 `dsmappname` 和 `ui/config` 中的 `type:"app"`/`appWindow`/`depend` 相互对应，
  `allUsers:false`，单实例窗口。

升级后的实机已提供新 `ui/config` 与 `dsm-wrapper.js`（HTTP 200），旧 `.url` 条目已移除，
控制面版本为 `1.0.0-0004`、状态仍为未配置。DSM 会缓存桌面应用定义，用户需刷新 DSM 页面
（或重新登录/重开套件中心）后再点击“打开”。当前只完成了静态注册和路径检查，最终窗体
外观/点击行为由用户在真实 DSM 页面确认。

### 3.8 DSM 风格界面与监听地址快捷项（`1.0.0-0005`）

`1.0.0-0005` 只修改前端（`app/ui/index.html`、`app.css`、`app.js`）和包版本，后端、套件
安装脚本及原生窗口注册未改。页面配色改为 DSM 7 风格的扁平蓝白体系（主色 `#0067e6`、
白色面板、浅灰蓝背景、细边框、小圆角、紧凑按钮/输入框和系统字体），保留全部原有功能。

服务配置的监听地址下方增加由 `/status` 的 `detected_addresses` 动态生成的快捷项：

- **全部监听（IPv4）**：`0.0.0.0`；
- **全部监听（IPv6）**：`::`；
- **本机 IPv4**：当前检测到的本机 IPv4（文档示例 `192.0.2.10`，真实地址已脱敏）；
- **本机 IPv6**：当前检测到的本机 IPv6（文档示例 `2001:db8::10`，真实地址已脱敏）。

点击快捷项会填入并高亮对应地址，仍可手动输入；当前值是已保存地址时会自动高亮。每个地址
是单选项（界面以 `aria-pressed` 表示）。状态轮询不会覆盖用户正在编辑的地址。

后端地址校验此前已接受上述格式，本次实机验证了真实绑定和转发（这些测试在升级 0005 前、
相同的 0004 后端上完成，测后清除配置并恢复未配置）：

| 监听选择 | 实际绑定 | 端到端 |
| --- | --- | --- |
| 全部 IPv6 `::` | 仅观察到 `tcp6/udp6 :::18393` | 经 `[::1]:18393` 的 sslocal 测试 TCP/UDP 均通过 |
| 本机 IPv4（真实地址已脱敏） | 只监听该 IPv4 的 TCP/UDP 18394 | 经该地址 TCP/UDP 均通过 |
| 本机 IPv6（全局地址） | 只监听该 IPv6 的 TCP/UDP 18395 | 经该地址 TCP/UDP 均通过 |

IPv4 全部监听 `0.0.0.0` 已在前序 TCP/UDP 测试中使用。`::` 的 IPv4 映射访问行为未单独作为
“IPv4+IPv6 合一监听”承诺；界面按协议分别提供“全部监听（IPv4）”与“全部监听（IPv6）”。
升级后实机静态资源已确认返回新 CSS/JS（HTTP 200）并包含快捷项逻辑及原生窗口配置；控制面
版本 `1.0.0-0005`、未配置未启用。界面视觉与按钮点击尚未人工截图验收。

### 3.9 静态资源缓存修复（`1.0.0-0006`）

用户升级到 `0005` 并重新打开窗口后，实机服务端确实已返回新 CSS/JS，但浏览器仍在原生窗口
的 iframe 中复用缓存中的旧 `index.html`、`app.css` 和 `app.js`，因此看不到新视觉和地址
快捷项。`1.0.0-0006` 不改变功能或外观，只修复缓存命中方式：

- 构建时把 `index.html` 中 `app.css`、`app.js`、`vendor/qrcode.js` 的 URL 写入
  `?v=1.0.0-0006`（源文件使用 `__APP_VERSION__` 占位符，`build_package.py` 替换并校验）；
- `dsm-wrapper.js` 的 iframe URL 改为
  `index.html?v=<版本>&t=<窗口创建时间>`，每次新建窗口都会得到新的缓存键；
- 构建校验禁止占位符残留，确保包内 index 的 CSS/JS 引用都包含当前版本。

升级后实机静态内容已验证：index 的三个资源引用含 `v=1.0.0-0006`，wrapper 使用版本和
`new Date().getTime()` 生成缓存键，带版本参数的 CSS/JS 均 HTTP 200；控制面版本为
`1.0.0-0006`、未配置未启用。`dsm-wrapper.js` 自身由 DSM 桌面在整页加载时载入，**安装新版
后的第一次必须刷新整个 DSM 页面（`Ctrl+F5`）或退出再登录**，再打开窗口；只关闭/重新打开
应用窗口不会重新加载已常驻 DSM 页面的 Ext 类定义。之后每次新开窗口自动绕过旧缓存，
从 `0007` 起可在侧边栏底部用 `套件 1.0.0-0007` 确认加载的是新版本。

### 3.10 参照 DSM 管理控制台重排界面（`1.0.0-0007`）

用户提供 Synology Drive 管理控制台截图，要求界面参照该图片调整。`1.0.0-0007` 重新组织
HTML 与 CSS：

- **壳层**：左侧 220 px 浅色侧边栏，右侧浅蓝灰背景内容区；不再在内容顶部使用自定义品牌条。
  DSM 原生 `SYNO.SDS.AppWindow` 继续提供外层标题栏和窗口按钮。
- **侧边导航**：五个带图标的入口：总览、服务配置、客户端连接、运行日志、运行信息；当前项
  使用浅蓝底圆角块。点击使用 `scrollIntoView` 滚动到对应分区，滚动时按视口位置自动同步
  高亮。窄窗口（≤920 px）侧边栏变为顶部横向导航。
- **总览**：大号圆形状态图标（正常为绿色对勾，异常为红/橙提示）、大标题和摘要；下面单独
  一张“服务概览”卡片，三列居中显示监听端口、加密与传输、代理进程 PID，配线框图标。
- **卡片**：白底、浅灰边框、细阴影、小圆角；各区标题下有分隔线，整体参照截图的白底/淡蓝灰
  管理控制台视觉；标题字体和状态字号放大。
- **配置表单**：保留 DSM 蓝主色、地址快捷项、三列端口/加密/传输布局、密码写-only与所有
  原有控件；分享链接与二维码、日志、运行信息按同一卡片风格纵向排列。
- 原生窗口默认尺寸改为 1200×780，最小 760×560；`__APP_VERSION__` 缓存键继续由构建脚本
  替换成 `1.0.0-0007`，JS/CSS/二维码库均带版本参数。

静态验证：lxml 解析 HTML、58 个 id 无重复、JS 引用的 id 均存在、五个导航目标均存在、
`node --check` 通过。实机升级到 `1.0.0-0007` 后，服务端 HTML 含侧栏壳层和五个导航项、
地址快捷区，带 `v=1.0.0-0007` 的 CSS（13977 字节）/JS（28294 字节）为 HTTP 200；控制面为
运行、未配置未启用。界面实际视觉需用户刷新 DSM 后确认。

### 3.11 DSM 防火墙内置应用程序注册（`1.0.0-0009`）

用户希望从 DSM 防火墙的“内置应用程序列表”选择 Shadowsocks Rust。按 Synology Package
Developer Guide 的 Port 规范，`1.0.0-0009` 增加：

- 外层 SPK 的 `conf/resource`：`port-config.protocol-file = port_conf/ShadowsocksRust.sc`，
  并保留 `systemd-unit`；资源文件必须在 SPK 外层，不能只放到 `package.tgz`。
- payload 的默认 `port_conf/ShadowsocksRust.sc`：`[shadowsocksrust]`、`title="Shadowsocks Rust"`、
  `desc="Shadowsocks Rust Proxy"`、`port_forward="no"`、默认 `dst.ports="8388/tcp,udp"`。
- `src/internal/firewall`：按当前端口和模式生成 `.sc`。模式映射为
  `tcp_and_udp→tcp,udp`、`tcp_only→tcp`、`udp_only→udp`；通过包用户可写的
  `target/port_conf/ShadowsocksRust.sc` 原子写入（0644）。
- `src/internal/control/firewall.go`：控制进程在启动、配置保存/启用成功后同步定义；仅当
  `/usr/local/etc/services.d/ShadowsocksRust.sc` 缺失或内容不同，才调用 setuid 的
  `/usr/syno/sbin/synopkghelper update ShadowsocksRust port-config`。失败只记录控制日志，
  不阻塞代理启停。**不修改防火墙策略或规则**，只让 DSM 内置应用选择器看到当前端口/模式。

实现过程中 `0008` 曾把 `resource` 错放进 `package.tgz`，实机 `/var/packages/.../conf/resource`
仍是旧的 `systemd-unit`，内置定义未安装；`0009` 修正到 SPK 外层后验证通过。实机升级
`0009` 后：安装 resource 含 `port-config`；`/usr/local/etc/services.d/ShadowsocksRust.sc`
存在、644、`tcp_and_udp` 模式、端口与用户已保存的 `18218` 一致；控制日志记录
`firewall built-in application updated ... port=18218 mode=tcp_and_udp`。用户保存的配置、
代理进程和启用状态均保留，未修改防火墙规则，未清空用户配置。`go test ./...`（包括
`internal/firewall` 的三种模式渲染、非法值、幂等原子写测试）和 `go vet ./...` 通过。

用户在 DSM 的“控制面板 → 安全性 → 防火墙”编辑规则时，端口选择“从内置应用程序列表
选择”，即可看到 **Shadowsocks Rust Proxy**（协议列 Shadowsocks Rust）；已有防火墙窗口
需重新打开刷新列表。修改端口/模式后声明会自动同步，已有防火墙规则可能需要重新选择该
应用。声明只进入防火墙列表（`port_forward="no"`），不进入路由器端口转发内置列表。

### 3.12 点击窗口内部置顶修复（`1.0.0-0010`）

用户反馈其它 DSM 应用点击窗体内部任意位置即可置顶，本套件必须点标题栏。原因：管理页位于
同源 iframe，鼠标按下的 DOM 事件发生在 iframe 自己的 document，不冒泡到 DSM 桌面的
ExtJS 窗口；只有标题栏事件落在父页面，才触发 `SYNO.SDS.AppWindow` 的激活/抬升逻辑。

`1.0.0-0010` 只修改前端 JS：

- `app/ui/app.js` 新增 `raiseDsmWindow()`，在 iframe document 的捕获阶段监听 `mousedown`、
  `touchstart` 和 `focusin`；通过 `window.top.SYNO.SDS` 找到当前套件窗口（构造函数保存的
  `SYNO.SDS.ShadowsocksRustWindow`，或 `AppMgr.getByAppName(...)` 回退），请求置顶。
- `app/ui/dsm-wrapper.js` 的 `AppWindow` 新增 `raiseWindow()`：优先
  `SYNO.SDS.WindowMgr.bringToFront(this)`；随后遍历父页面 `.x-window, .syno-app-win` 计算
  最大 z-index，并 `this.setZIndex(maxZ + 10)`；必要时 `setActive(true)`。不调用 `toFront()`，
  避免它把键盘焦点从 iframe 的输入框抢回 Ext 窗口。构造函数把当前窗口赋给
  `SYNO.SDS.ShadowsocksRustWindow`。
- 对升级前已加载在 DSM 页面中的旧 wrapper，`app.js` 内置同样的窗口管理器/z-index 回退
  逻辑；完全独立打开页面（非 DSM iframe）时静默不执行。全部脚本为本地外部文件，符合
  现有 CSP。

该修复参考了当前可用的第三方 synOCR v2.2.0 对同类 iframe 窗口的置顶处理。构建后的实机
已返回新的版本化 JS，包含 `raiseDsmWindow`/捕获监听、`raiseWindow` 与窗口全局引用；
`node --check` 通过。升级后控制面版本 `1.0.0-0010`、用户配置仍为已启用并运行（`::`、
端口 18218、chacha20-ietf-poly1305、TCP+UDP），防火墙 `.sc` 仍为 18218；测试临时目录
已删除。点击置顶行为需用户在刷新 DSM/重新打开窗口后确认。

### 3.13 输入二进制目录整理

原先放在工作区顶层的 `shadowsocks-v1.25.0.aarch64-unknown-linux-musl/` 有 `ssserver`、
`sslocal`、`ssmanager`、`ssservice`、`ssurl` 五个文件，约 37.9 MiB。整理后只保留：

- `vendor/shadowsocks/v1.25.0/aarch64-unknown-linux-musl/ssserver`（8,335,920 字节，SHA-256
  `9a836be84d6dbacfe727dd22ea6b3e169b633568bb9e27171e1eba625ae1655f`）——构建必需并进入
  套件 `bin/ssserver`；
- 同目录 `sslocal`（9,999,088 字节，SHA-256
  `25767d90f77346315bdcc5f243138f7e1824e600e9f3006c99af0e866f93498f`）——只作为 TCP/UDP
  端到端测试客户端，不进入套件。

未使用的 `ssmanager`、`ssservice`、`ssurl`（约 20.4 MiB）和原下载目录已删除。
`build/build_package.py` 的 `VENDOR` 已指向新路径；`vendor/README.md` 记录来源、校验值和
清理说明。用新路径重新运行 `build/build_package.py` 成功，产物仍为
`ShadowsocksRust_rtd1296-1.0.0-0010.spk`，SHA-256 仍为
`4ab4f7b80c478b16af4b9d8677d7ba5ae5b8e67cea33d0b78cdb9c200ed12850`，与搬迁前构建逐字节一致，
说明整理没有影响构建产物。`app/THIRD_PARTY_NOTICES.md` 中“来自用户提供的目录”的历史来源
说明保持原样，不影响迁移后的构建路径。

### 3.14 vendor 缺失自动下载与代理回退

`build/build_package.py` 现在先检查 vendor：默认要求
`vendor/shadowsocks/v1.25.0/aarch64-unknown-linux-musl/` 下的 `ssserver` 与 `sslocal`；
文件齐全时不访问网络，继续核对固定 SHA-256。任一文件缺失时：

1. 默认从官方
   `https://github.com/shadowsocks/shadowsocks-rust/releases/download/v1.25.0/`
   下载 `shadowsocks-v1.25.0.aarch64-unknown-linux-musl.tar.xz` 和 `.sha256`。
   `--latest` 则先访问 Releases 的 `/latest` 重定向解析当前最新 tag，再下载该 tag 的产物。
2. 校验发布页 `.sha256` 与压缩包 SHA-256；默认固定版本的压缩包校验值是
   `2c24915b56a05effdab5898848bacfbcb625bc277b18febafc7a3aa45f87f3b0`。只从压缩包读取
   AArch64 ELF 的 `ssserver`/`sslocal`，核对各自固定哈希（固定版本模式）或核对下载校验值
   （latest 模式），再原子写入 `vendor/shadowsocks/<tag>/aarch64-unknown-linux-musl/`。
   latest 的新上游版本会明确打印“未在 DS218play 实机验证”的警告。
3. 所有 GitHub 请求先直连；遇到连接类错误自动使用本地 HTTP 代理
   `http://127.0.0.1:7890` 重试。可用环境变量 `SS_RUST_PROXY` 改地址，`off` 禁用回退。
   默认固定版本与 `--latest` 的 `upstreamVersion` 会写入编译参数；包版本 `VERSION` 仍由
   维护者决定，采用未验证的新上游后应自行升级并重新测试。

实测：把原 vendor 目录临时移走后运行默认构建，脚本自动下载并验证 `v1.25.0`，下载的两个
文件哈希与原有文件完全相同，重建的 SPK 仍为 `4ab4f7...12850`、逐字节一致。运行
`--latest` 成功解析并确认最新版本仍为 `v1.25.0`。另将模块直连模拟为失败，使用
`127.0.0.1:7890` 成功取得 GitHub Release 校验文件（HTTP 200）。测试后原 vendor 已恢复。

### 3.15 仓库隐私信息清理与命名空间中性化（`1.0.0-0011`）

准备发布到 GitHub 时重新扫描了追踪文件，发现开发记录里包含实际登录用户名、管理组成员、
局域网 IPv4 地址和全局 IPv6 地址，包元数据与 ExtJS 应用类名也使用了含用户名的反向域名。
`1.0.0-0011` 及仓库清理做了如下修改：

- 应用命名空间从含用户名的值改为中性的 `com.dsmssrust.ShadowsocksRust`，同步更新
  `INFO.dsmappname`、`ui/config`、`ui/dsm-wrapper.js`、`app.js` 的 AppMgr 回退名称，
  以及探针的对应配置和历史记录。
- `app/INFO` 与 `probe/INFO` 的 `maintainer`、`distributor` 改为 `dsm-shadowsocks-rust`。
- `DEVELOPMENT.md` 不再写出真实登录名和管理组成员，IPv4/IPv6 示例改为文档保留地址
  `192.0.2.10` / `2001:db8::10`，原值已从追踪文件移除。
- `src/internal/localauth/localauth_test.go` 的测试账号改为 `tester`，测试语义不变。
- 升级实机到 `1.0.0-0011`（SHA-256
  `8f5b4c08536e579689f3883ce9da6df356b4d7e447a88cfdd9fc8b5701343ef0`）：状态为
  running，原配置（`::`、18218、chacha20-ietf-poly1305、TCP+UDP）与防火墙 `.sc` 保留；
  服务端启动配置只引用新命名空间，包内已无旧的含用户名命名空间字符串。需刷新 DSM 页面以加载
  新的应用类定义。
- Git 仓库历史已重建，旧提交中的用户名、IP 和之前误提交的产物不再存在于对象库；
  `test-artifacts/`、`.env`、`.test-state/`、`.build/` 与所有 SPK 保持忽略，仅本地保留。

## 4. 总体架构

```text
管理员浏览器中的 DSM 桌面
        │ 同一 DSM 来源、DSM 登录 Cookie
        ▼
DSM 自带的 Web 服务
  ├─ 静态 UI 资源：HTML / CSS / JS / 本地二维码库
  └─ 受保护的 CGI 适配器 ui/cgi/api.cgi（ssweb）
        │ 每次请求验证 DSM 会话、管理员身份和 CSRF
        │ 仅经本机 Unix 域套接字通信
        ▼
ssctl 控制进程（包用户）
  ├─ 唯一配置与状态的所有者
  ├─ 配置校验、原子写入、日志轮转、健康检查
  └─ 启动、观察和停止自己的子进程
        ▼
ssserver（包用户，随附的 v1.25.0 二进制）
        │
        └─ 对外提供 Shadowsocks TCP/UDP 服务端口

Shadowsocks 客户端 ───────────────► NAS 的 TCP/UDP 服务端口
```

**组件职责**

- `ssserver`：只负责 Shadowsocks 协议与转发。使用包内绝对路径启动，不通过 `PATH` 查找，
  不经过 shell，不接受来自 UI 的任意命令行参数或插件配置。
- `ssctl`：长驻的包用户进程，由 `start-stop-status` 启动。它是配置、期望启用状态、子进程和
  最近日志的唯一所有者。它监听文件系统内的 Unix 域套接字，不监听 TCP/UDP 管理端口。
- `ssweb`（`ui/cgi/api.cgi`）：短生命周期 CGI。只处理认证、请求大小与方法校验、CSRF、JSON 编解码，再调用
  `ssctl`。它不直接写配置文件，不直接启动或杀死 `ssserver`。
- 静态 UI：只交付浏览器可直接加载的 HTML、CSS、JavaScript 和本地资源，不运行 Node.js，
  不在运行时依赖外部 CDN，也不直接调用 DSM 私有管理 API。后端接口与 UI 同版本交付，
  接口只承诺在本套件内部兼容。

建议用 Go 编写 `ssctl` 和 CGI 适配器，以 `CGO_ENABLED=0`、`GOOS=linux`、`GOARCH=arm64`
交叉编译。这样不依赖 DSM 可能未预装的 Python、PHP、Node.js 或第三方动态库。选择其他实现
语言也可以，但必须满足相同的静态依赖、权限、接口和测试约束。

这里把“控制进程存活”和“代理已启用并运行”分开。管理员在套件窗口里关闭代理后，控制进程
仍存活，所以窗口还能用于重新启用和改配置；在 Package Center 停止套件则会停止控制进程和
`ssserver`，此时管理窗口显示“套件服务未运行”，需要先在 Package Center 启动套件。

## 5. DSM 套件结构与生命周期

### 5.1 规划的工程结构

```text
DSM_SS_RUST/
├─ DEVELOPMENT.md
├─ vendor/shadowsocks/v1.25.0/aarch64-unknown-linux-musl/ssserver
├─ src/                         # 控制进程、CGI 适配器及共享校验代码
├─ ui/                          # 页面、脚本、图标、本地二维码库、简体中文文案
├─ spk/
│  ├─ INFO
│  ├─ PACKAGE_ICON.PNG
│  ├─ PACKAGE_ICON_256.PNG
│  ├─ conf/privilege
│  └─ scripts/{preinst,postinst,preuninst,postuninst,preupgrade,postupgrade,start-stop-status}
├─ tests/
├─ build/                       # 可重复构建、载荷校验和版本写入
└─ dist/                        # 本地构建的 .spk 与 SHA-256；不纳入 Git，发布到 GitHub Releases
```

`package.tgz` 预计包含 `bin/ssserver`、`bin/ssctl`、CGI 可执行文件及 `ui/` 下的静态资源。
`ui/config` 是 DSM 桌面启动配置，与运行时业务配置不是同一个文件。打包时用版本化清单明确
列出内容，排除开发文件、密码、日志、私钥和未选中的上游二进制。

### 5.2 INFO 基线

以下为工作名和示例值，实施时统一固定名称和反向域名；这是自用套件，不提交商店发布，
也不能对外冒充 Synology 官方套件。

| 字段 | 计划值 |
| --- | --- |
| `package` | `ShadowsocksRust`（工作名，也是后续包用户和路径名） |
| `version` | 套件自有版本，例如 `1.0.0-0001`；与上游 `v1.25.0` 分开显示 |
| `arch` | `rtd1296` |
| `os_min_ver` | `7.0-40000` |
| `dsmuidir` | `ui` |
| `dsmappname` | 桌面配置中唯一的反向域名应用 ID |
| `displayname` / `displayname_chs`、`description` / `description_chs` | 简体中文文案 |
| `maintainer` / `distributor` 等 | 填写实际自用维护者标识；不需要公开支持地址或商店发布资料 |

不设置 `adminport`，因为管理界面由 DSM 自己的 Web 服务提供，没有第二个管理监听端口。v1
不申请 `conf/resource` 的端口、服务、防火墙或系统配置 worker；若以后增加，必须逐项评审。
`os_min_ver` 是安装门槛，不等于兼容性证明。最低版本已定为 DSM 7.0；不能只在一个 DSM 7.x
版本上测试，却无依据地宣称所有 7.x 都已支持。测试和交付记录要列出实机测过的精确版本与
build，未测组合标为“未验证”。

### 5.3 权限与文件位置

`conf/privilege` 的基线是：

```json
{
  "defaults": {
    "run-as": "package"
  }
}
```

不添加 root 控制脚本、提升二进制权限或 capabilities。DSM 7 对未签名第三方套件请求 root
有严格限制，而本方案不需要 root；代理端口限定在非特权范围。如果以后要支持 1024 以下的
端口，应重新做安全设计，v1 直接拒绝。

| 位置 | 用途 | 约束 |
| --- | --- | --- |
| `/var/packages/ShadowsocksRust/target/` | 程序、UI、只读资源 | 升级时会被替换，不存唯一配置或日志 |
| `/var/packages/ShadowsocksRust/var/config/` | 业务配置与备份 | 目录 `0700`，含密钥文件 `0600` |
| `/var/packages/ShadowsocksRust/var/run/` | 套接字、PID、运行状态 | 目录 `0700`，套接字 `0600`，仅控制进程所有 |
| `/var/packages/ShadowsocksRust/var/logs/` | 受控轮转的日志 | 目录 `0700`，文件 `0600` |

代码通过脚本提供的包路径确定目录，不把用户名家目录或固定卷号写死。创建和写入使用
`umask 077`、临时文件加同目录原子重命名；拒绝跟随可替换的符号链接。安装后核对实际权限。
CGI 必须以包用户身份执行且能安全访问控制套接字；若目标 DSM 上实际 UID 不同，应修正部署方式，
不能把套接字改成所有用户可写。

### 5.4 生命周期

- `preinst`：只检查，不产生副作用。`postinst`：创建所需目录、初始化为“未配置且未启用”，
  安装或设置权限，不自动生成或启动代理。
- `start-stop-status start`：幂等启动 `ssctl`。有有效配置且 `enabled=true` 时由它启动
  `ssserver`；否则仅控制面运行。`stop`：先停止自己的代理子进程，再停止控制进程，设置停止
  标记或删除套接字，不因停止而把用户保存的 `enabled` 改成 `false`。
- `status`：按 DSM 约定返回 0（运行）、1（有 PID 但进程已死）、2（有锁但进程已死）、
  3（未运行）、4（未知）、150（损坏）。状态查询不启动进程、不修改状态。进程身份要结合
  PID、启动时间和自己的状态文件，不能只信一个可能被复用的 PID。
- 套件窗口内的“启用/停用代理”只改变期望启用状态和 `ssserver`；Package Center 的启停控制
  整个套件。两者都写入状态时由 `ssctl` 串行化，不能互相覆盖。
- `preupgrade` / `postupgrade`：保留业务配置，迁移必须幂等并有上一版本备份；升级前后保持
  原先是否启用代理。升级时先完整停止旧的代理和控制器，再启动新版本。
- `preuninst` 在升级和卸载时都会被调用。只有 `SYNOPKG_PKG_STATUS=UNINSTALL` 才清空本套件
  `var` 下的密码、分享链接、配置、日志和运行状态；`UPGRADE` 时必须保留，严禁把清理无条件
  放在 `preuninst` 或 `postuninst`。默认清除是已确认的固定行为，不提供“卸载时保留配置”的
  开关或隐式保留；需要保留的信息应在卸载前由用户自行备份。实测 DSM 会留下空的
  `@appdata`/`@appconf`/`@apphome` 容器目录和包用户，包用户无法删除 root 所有的父目录下的
  这些容器；验收以内容全部清空为准，不把删除空目录或 DSM 自己管理的账号当成套件职责。

脚本以 `/bin/sh` 和 DSM 自带基础工具可执行为限，不假定有 bash、Python、jq 或 systemd 用户
实例。复杂状态机放在编译好的控制进程里，脚本保持薄而幂等。

## 6. 运行设计与配置

### 6.1 状态模型

控制面与数据面分开报告：

- 控制面：`running`、`unavailable`、`fatal`。
- 代理：`unconfigured`、`disabled`、`starting`、`running`、`stopping`、`backoff`、`error`。

“运行中”至少表示受管子进程存活，并且本机已观察到所配置协议的监听；UDP 模式下还要检查
UDP 绑定。若只启用 TCP 则不要求 UDP。它不表示公网可达、路由器已转发或客户端一定能连通。
窗口必须把“已在 NAS 本机监听”和“外部仍未验证”分开说，不伪造在线客户端、吞吐量或连通性。
最后错误、开始时间和失败次数可用于诊断。

用户停用后不自动拉起；意外退出则按有上限的指数退避重启，并保留 `enabled=true`。超过重试
门槛进入 `error`，由管理员查看日志、修复配置或手动重试，避免在可用内存有限的设备上形成崩溃
循环。正常重启、配置切换和 Package Center 停止不计入崩溃退避。

### 6.2 进程管理

`ssctl` 直接创建并持有 `ssserver` 子进程，记录其 PID、启动时间和期望配置。只向这个已确认
属于自己且启动时间匹配的进程发信号，不按进程名全局杀进程。停止先发送终止信号并等待，
超时后才强制结束；保证控制套接字、临时文件和子进程在正常停止时被回收。

启动子进程只能使用包内 `ssserver` 绝对路径和一个由控制进程生成的配置文件路径。运行配置
不通过命令行传密码，不拼接 shell 字符串，不开放额外参数。先写好配置并设好权限再启动。
启动后用子进程退出通知和本机端口探测确认结果，不能仅凭 `fork` 成功就显示“运行中”。
保留有界日志缓冲，不向无界内存数组追加内容。

### 6.3 业务配置与上游配置分离

控制进程保存自己的、带版本号的配置，例如：

```json
{
  "schema": 1,
  "enabled": false,
  "listen_address": "0.0.0.0",
  "port": 8388,
  "method": "aes-256-gcm",
  "password": "<只在服务端保存的密钥>",
  "mode": "tcp_and_udp"
}
```

这是存储模型，不是直接交给 `ssserver` 的配置文件。`ssctl` 按白名单映射为上游格式，只写
该版本已测试的字段；未知字段拒绝，不把 HTTP JSON 原样透传。`ssserver` 的生成配置另存为
`0600` 文件，因为它必须包含可用的密码。`password` 在普通读取接口中只返回
`password_set: true`，不回显原值；留空提交表示保持原密码，填写新密码并保存才替换。
密码无法哈希保存，因为服务重启时必须以原值认证客户端，所以文件权限与备份保护是边界的一部分。

初始状态没有密码，`enabled=false`。首次配置由管理员生成高熵密码或输入自己的密码；空密码
永远无效。密码拒绝控制字符，设置合理的最小长度，并提示 Shadowsocks 不会对口令做慢哈希，
应使用随机长口令。保存成功不是启用，只有明确的启用操作才改变运行状态。

**服务端校验规则**

- 只允许字符串、布尔值和范围内的整数，拒绝未知字段、重复键、超长请求和非法 UTF-8。
- 端口只允许 `1024–65535`；默认 `8388`。不能占用 DSM 管理或常用服务端口，也不能占用
  其他进程正在监听的协议端口。检查时不能把当前 `ssserver` 自己占用的端口误判成冲突。
- 监听地址只接受通配 IPv4 `0.0.0.0`、通配 IPv6 `::` 或本机当前存在的单播地址，不接受
  主机名、URL、命令片段和任意接口名。IPv6 双栈行为、客户端地址及可用性须单独实测。
- 模式限已验证的 `tcp_and_udp`、`tcp_only`、`udp_only`，默认同时启用 TCP/UDP。
- 加密方法只接受该 `ssserver` 版本实测通过的 AEAD 白名单。默认 `aes-256-gcm`；
  `aes-128-gcm`、`chacha20-ietf-poly1305` 等名称以二进制实际接受者为准，通过互操作测试后
  才展示。禁止 `rc4-md5`、`table` 等过时或明文方法，不自动降级。
- 不提供插件、任意上游字段、日志级别或自定义启动参数入口；`ssserver` 使用其已验证的
  默认日志级别。

### 6.4 保存、应用与回滚

1. CGI 把请求交给 `ssctl`；控制进程持有唯一的写锁，读取当前配置，在内存中校验候选值。
2. 未显式要求应用时，只保存并原子替换配置，下次启用再使用；已启用时，“保存并应用”会让
   新配置生效，不能把一半写入的文件交给 `ssserver`。
3. 需要切换运行配置时，先置为切换中并保存上一份可用配置和运行快照。停止旧子进程后，用
   候选配置启动并检查是否存活且监听成功。
4. 启动或本次健康检查失败，则停止失败的新进程、恢复上一份配置并尝试恢复旧服务。若旧服务
   也无法恢复，要如实报告错误，不能显示成功。回滚结果也写入脱敏日志。
5. 更换端口、密码或加密方法会断开现有客户端；对已启用配置点击“保存并应用”时可在同一
   事务中重启代理，界面用按钮文字明确这一影响。仅切换启停不要求重启整个控制进程；
   Package Center 停止不接受控制 API 的延迟启动请求。

并发操作串行执行：一次请求处理中再次点击按钮不会产生两个 `ssserver`。GET 永不改变配置或
运行状态。接口幂等性按动作定义，前端重复提交不能造成重复启动或重复轮转。

### 6.5 网络和防火墙边界

默认面向所有 IPv4 接口监听 `8388` 的 TCP 和 UDP。这是对外服务，不是本机反向代理。若需
固定到某个已分配 IP，可在校验后绑定该地址；地址后来消失会启动失败并显示原因，不会悄悄
改成监听全部接口。IPv6 使用独立的明确选项，不靠猜测内核双栈默认值。

DSM 防火墙、上游路由器 NAT/端口转发、运营商网络和客户端配置都在套件控制之外。安装不会
自动放行或关闭防火墙。用户文档需说明同时放行实际使用的 TCP/UDP，测试顺序为“本机监听 →
同一局域网客户端 → 外部网络”。界面可提醒“当前绑定所有接口，请确认防火墙策略”，但不应
承诺已公网可达，也不承诺绕过任何网络限制。不要为了“探测公网”而从 NAS 请求第三方服务。

### 6.6 日志与资源

捕获 `ssserver` 的标准输出和标准错误，由控制进程写入套件自己的有界日志；不依赖 cron 或
系统级 logrotate。最终实现为服务日志单文件 1 MiB、滚动保留 3 份，控制日志单文件 256 KiB、
滚动保留 2 份；窗口每次读取每类最近 250 行，不把全部日志装入浏览器或内存。日志可能包含客户端地址、目标地址和
连接时间，属于敏感元数据；必须为 `0600`，并有明显的“清空日志”。密码、完整 `ss://` 链接、
请求体和认证 Cookie 永不写日志；错误文本与诊断导出走同一脱敏函数。

不在 v1 暴露实时吞吐、连接数或“保护了多少流量”。随附服务端没有为此提供已验收的统计
接口，不能从日志粗略计数后冒充准确流量。实机 `MemTotal` 为 659100 kB，而设备标称 1 GB；
资源预算按较少的一侧做，控制进程和 `ssserver` 空闲时合计新增常驻内存目标不超过 64 MiB，
状态接口局域网 p95 目标不超过 300 ms，
窗口在正常局域网中的首次可用时间目标不超过 2 秒。这些是待基准测试验证的目标，不是预先
宣称的结果；测试须同时记录空闲、单客户端和并发转发时的内存、CPU 与句柄数，禁止忙轮询。

## 7. DSM 桌面网页管理界面

### 7.1 集成方式

通过 `dsmuidir="ui"` 让 DSM 暴露套件 UI。最终版在 `ui/config` 的 `dsm-wrapper.js` 节注册
`type:"app"` 的 `com.dsmssrust.ShadowsocksRust.AppInstance`（`dsmappname` 指向它）和
`com.dsmssrust.ShadowsocksRust.AppWindow`；后者继承 `SYNO.SDS.AppWindow`，在同源 iframe 中加载
`/webman/3rdparty/ShadowsocksRust/index.html`，提供 DSM 原生浮动窗口、拖拽缩放、最大化和
最小化，不再打开新浏览器标签页（实现见 3.7）。入口只使用 DSM 自带 Web 服务，不额外监听
管理端口，不加载外网脚本。`ui/config`、`dsm-wrapper.js` 和页面在实机均返回 HTTP 200，
注册格式与已验证的第三方原生窗口示例一致；实际点击后的视觉与交互由用户在 DSM 页面确认。

页面是 DSM 同源页面，但不假定能访问父窗口的 JavaScript 对象。前端每次加载或刷新先请求
同源 `/webman/login.cgi?enable_syno_token=yes`，从 `success` 响应取得 `SynoToken`，再以
`X-Syno-Token` 请求头调用套件 CGI；这条路径已在 DSM 7.4.1 实测。令牌只保存在当前页面内存，
不放 URL、不写日志；获取失败时提示用户重新登录 DSM。若以后要加应用级 CSRF 令牌，必须在
这条已验证的 DSM 令牌之外附加，不能以自定义 Cookie 取代它。

`allUsers=false` 只控制菜单可见性，不是授权。即使普通 DSM 用户猜到页面地址，CGI 也必须
返回未认证或禁止访问。静态 HTML 本身可以加载，但不应包含配置、密码或日志；所有敏感数据
只经受保护的 CGI 获取。控制套接字和配置目录不放在静态 UI 目录下。

### 7.2 页面和操作

| 区域 | 内容 | 关键行为 |
| --- | --- | --- |
| 首次配置 | 监听地址、端口、加密方式、密码、TCP/UDP 模式 | 明确“尚未配置”；生成随机密码；保存并启用，或只保存 |
| 状态 | 控制面、代理、监听摘要、运行时长、最近错误 | 状态词与颜色一致；轮询仅在窗口可见时进行，不显示虚构指标 |
| 操作 | 启用、停用、重启代理 | 操作期间禁用重复点击；结果以后端回读状态为准；重启/停用有影响说明 |
| 客户端连接 | 显示参数、复制 SIP002 `ss://` 链接、显示二维码 | 仅管理员主动点击后短时获取含密码的链接；不缓存、不入日志；离开页面或关闭对话框即清除 |
| 日志 | 代理服务日志、控制进程日志、刷新与清空 | 不提供任意命令、插件、日志级别或原始 JSON 编辑 |
| 诊断 | 套件版本、上游版本、端口监听事实、最近错误代码 | 提供“复制脱敏诊断信息”；不自动外发 |

密码输入框不回填已有值，留空提示“保持不变”，不能把掩码字符提交成新密码。二维码由随包
交付的本地库在浏览器内生成，或由后端返回一次性 PNG；无论哪种方式，分享链接都被视为
密码等价物。SIP002 的编码方式、IPv6 地址和特殊字符需用真实客户端互操作验证，不能只验证
字符串能生成。

窗口在 Package Center 停止套件后可能仍在浏览器里，但后端不可达；应显示可理解的“套件
服务未运行，请从 Package Center 启动”而不是空白页或假成功。控制 API 暂时失败时保留用户
尚未提交的表单内容，并明确区分“请求失败、结果未知”和“服务已经停止”。

## 8. 接口与安全设计

### 8.1 接口约定

最终实现以一个同源端点 `ui/cgi/api.cgi?op=<操作>` 提供内部 JSON 接口；操作固定为下表六种。
CGI 认证后只把允许的操作转发给 `ssctl` 的私有 Unix 套接字路由（同名 `/status`、`/config`、
`/action`、`/logs`、`/share-link`）：

| 方法与逻辑端点 | 用途 | 要求 |
| --- | --- | --- |
| `GET status` | 控制面与代理状态、配置摘要、检测到的本机地址 | 只读；不返回密码；结果来自 `ssctl` |
| `GET config` | 当前业务配置，密码只给 `password_set`/长度 | 管理员；只读 |
| `POST config` | 校验并原子保存，`enabled=true` 时在同一事务中应用 | 管理员；CSRF；JSON；字段错误为中文 |
| `POST action` | `enable`、`disable`、`restart`、`retry`、`clear_logs` | 管理员；CSRF；明确 `ok` 或错误码 |
| `GET logs` | 服务日志与控制日志，各最多最近 250 行 | 管理员；`no-store`；不返回密码/链接 |
| `POST share-link` | 按给定 NAS/DDNS 主机为当前配置生成 SIP002 `ss://` 链接 | 管理员；CSRF；`no-store`；响应含密码等价物、不写日志 |

应用输出的成功与失败采用稳定结构：`{ "ok": true, "data": ... }` 和
`{ "ok": false, "error": { "code": "...", "message": "...", "fields": ... } }`。认证失败用
HTTP 401/403；已认证请求的字段校验、配置应用失败、日志清空失败等应用层错误采用 HTTP 200
加 `ok:false`，以避免 DSM `synoscgi` 把错误体替换成它的 HTML 页，前端据此显示中文字段提示。
实测 403/5xx 或缺失令牌时网关仍可能返回 DSM HTML；前端同时看 HTTP 状态与
`Content-Type`，对非 JSON 响应显示“无权限/会话失效/套件服务异常”等通用提示，绝不能把
HTML 当成功数据。错误不返回堆栈、命令行、文件内容或密码；请求体限制 16 KiB 并严格解码；
日志读取限制行数和单行长度。

### 8.2 认证、授权与防跨站请求

- 每个 CGI 请求都要求 DSM 登录 Cookie 和 `X-Syno-Token` 请求头，并调用 DSM 的
  `authenticate.cgi` 确认登录用户，不能只依赖页面加载前检查一次。实测 DSM 7.4.1 上有效
  Cookie 加有效令牌时，包用户执行认证入口返回 0 并输出用户名；没有有效会话时返回退出码
  5 且无输出，CGI 将这种情况映射为 `401`。其他执行错误不能误报成“未登录”，但经过网关时
  可能表现为 DSM HTML；前端仍要按 HTTP 状态处理并引导重新登录。
- 服务端用 `/etc/passwd` 与 `/etc/group` 的非 root 可读副本判断当前用户是否为本地
  `administrators` 组成员（含主组），不能仅相信前端传来的 `isAdmin` 或 `allUsers`。
  `synouser`/`synogroup` 是 root 专用，包用户不得调用，也不需要调用。实测有效普通本地账号
  被拒绝为 403，本地管理员被允许；v1 只支持本地管理员，域/LDAP 账号因不在本地文件内而
  默认拒绝，不能宣称已支持。授权失败不得返回控制数据。
- 状态变更只接受 POST，并同时要求 Cookie 和 `X-Syno-Token`。前端每次加载/刷新从同源
  `/webman/login.cgi?enable_syno_token=yes` 获取 DSM 会话绑定的令牌，只放在请求头，不放
  URL、日志或持久化到套件数据。其作用与 POST 的 `Content-Type: application/json` 校验、
  同源 fetch 与严格 CSP 共同构成 CSRF 防线；不开放 CORS 或 JSONP。不能把 `SynoToken`
  换成一个无关的固定值。
- `api.cgi` 与 `ssctl` 的 IPC 只走包用户所有、权限 `0600` 的 Unix 域套接字；它不监听
  `0.0.0.0`、`localhost` TCP 端口或抽象命名空间。若套接字不可达，CGI 返回
  `control_unavailable` 给管理页，不泄露底层错误。
- 返回敏感数据的接口加 `Cache-Control: no-store`。管理页使用 `default-src 'self'` CSP，
  脚本/样式均为本地静态文件，无内联脚本或外部 CDN；不把秘密放入错误上报。CSP 位于页面
  meta 中，不包含无效的 `frame-ancestors` 声明。

### 8.3 威胁边界

需要防住的是：可达代理端口的网络攻击者、能打开 DSM 页面但没有管理员权限的用户、同一
浏览器发起的跨站请求、静态路径误配置、日志和构建产物泄密，以及普通本机用户读取配置。
不作为防御对象的是已经取得 root 或包用户执行权限的攻击者，以及 DSM 自身被攻破。泄露密码
或套件进程被利用时，攻击者可能获得包用户权限并代理到 NAS 可达的网络，因此限制入口、
不提供任意启动参数、及时跟进 `ssserver` 安全更新都很重要。

Shadowsocks 保护客户端到 NAS 这一段，不等于匿名服务，也不隐藏目标侧能看到的信息；是否
可用受网络策略影响，不能作为“绕过限制”的保证。产品文案和隐私说明要写清：不收集遥测，
但本地日志可能含连接元数据；管理员应只在自己拥有或获授权的网络中使用，并对公网暴露的
风险负责。公开代理端口没有额外的账号锁定层，强随机密码、限制来源防火墙和管理面隔离
需要在部署说明中明确。

## 9. 构建、测试与验收

### 9.1 构建要求

最终构建脚本 `build/build_package.py` 可在当前 Windows 开发环境生成 SPK：用 Python
`tarfile` 显式写入 Unix 权限与属主，不依赖 Windows 文件 ACL；需要 Go（交叉编译
`linux/arm64`、`CGO_ENABLED=0`）和 Pillow（生成图标），不依赖 DSM 专用工具链。
固定输入 `ssserver` 的 SHA-256 并嵌入原始 MIT 许可证。脚本校验外层 tar 无 `./`
前缀、脚本与二进制权限、ELF64 AArch64、包内清单后输出 `.spk` 与 `.sha256`。相同输入应
得到可比较、可追溯的产物，不把开发机路径或秘密打进包；最终归档已被 DSM 7.4.1 接受。

### 9.2 测试层级

1. **单元测试（已执行）**：`go test ./...` 覆盖配置字段白名单、保留旧密码、端口/地址限制、
   原子保存、日志轮转/清空、本地管理员判断、分享主机校验和禁用状态 API 测试；`go vet` 通过。
2. **AArch64 Linux 集成测试（已执行）**：在真实 DS218play 的 DSM 7.4.1 上用最终管理进程
   监督 `ssserver`，由独立 `sslocal` 进程完成 TCP、UDP、只 TCP、只 UDP 和三种 AEAD 的端到端
   测试；`sslocal` 只作测试夹具，未打进安装包。覆盖热切换、失败回滚、异常退出自动重试和
   包级启停恢复；另外验证了 `::`、本机 IPv4 和本机 IPv6 的绑定及端到端 TCP/UDP。没有做
   QEMU 或独立第二台主机的测试。
3. **DS218play 实机测试（已完成功能范围，仍缺视觉）**：最终包完成升级安装、全新安装、
   本地 CGI 实际 UID、管理员正/负授权、内存中的桌面初始化数据、HTTPS 静态资源与 API。
   未实际点击 Package Center 的图形化手动安装向导或肉眼查看未签名提示；未在可视化浏览器中
   人工检查布局/手机扫码；最低 DSM 7.0 未测试。
4. **生命周期测试（已执行）**：最终包通过全新安装→启动→配置/启用→热切换→失败回滚→
   强制结束自动重启→停用→启用→包级停止/启动→卸载清理→再次全新安装。未做整机重启、
   磁盘写满/只读、长时间浸泡、并发连接极限或所有重试耗尽进入 error 的实机场景。
5. **安全与资源测试（部分执行）**：实测无 Cookie 401、缺失令牌/非管理员 403、管理员正路径、
   配置响应不回显密码、日志不含密码、无 TCP 管理监听、无 root 进程，配置/运行文件权限
   0600。未做完整跨站 Origin/路径穿越/fuzz 测试；资源仅做功能期观察，尚未完成 6.6 节
   的空闲/并发内存和 p95 延迟基准。
6. **端到端可达性（仅 NAS 本机到局域网地址）**：测试在 NAS 上用 `sslocal` 连接
   `192.0.2.10:<端口>`（文档示例地址），经受管 `ssserver` 转发到本机回显目标并校验 TCP/UDP 内容。
   尚未从独立客户端电脑经真实局域网/NAT/运营商路径验证；DSM 防火墙与路由器端口转发仍需
   管理员按实际网络配置并测试。

### 9.3 交付状态

`1.0.0-0011` 在 DS218play / DSM 7.4.1-90080 上已满足自用 v1 的核心功能：通过本地安装路径
启停、配置、加密转发、回滚、升级、卸载和再次全新安装；管理员/非管理员权限、密码不回显
及日志脱敏均通过。已交付源代码、构建脚本、SPK、SHA-256、上游许可证、用户说明与本报告。

交付时必须保留的边界说明：图形化 Package Center/手动安装提示、DSM 原生窗口和调整后的
页面视觉尚未人工验收；DSM 7.0 未验证；尚未做独立第二台主机、公网/NAT、整机重启、并发
压力或长期资源测试。IPv6 本机绑定与经 `::1`/本机全局地址的端到端已完成，公网 IPv6 未验证。
不能把本记录表述为“全 DSM 7.x 已兼容”或“所有网络环境已测试”。

## 10. 实施顺序与风险

实施状态：

1. **技术探针（完成）**：已在 DS218play / DSM 7.4.1 验证 AArch64 `ssserver` 回环、
   `rtd1296` 套件安装、包用户脚本和 CGI、UDS、管理员正/负授权、升级卸载清理和桌面
   `Initdata` 注册。
2. **服务内核（完成）**：`ssctl` 已接管 `ssserver`，实现原子保存、健康检查、事务回滚、
   自动退避重试、日志、分享链接和管理 API，并完成真实代理的 TCP/UDP 验证。
3. **桌面管理界面（功能完成，视觉待人工验收）**：简体中文单页、配置、启停、重启、日志、
   分享链接/二维码均完成；通过真实 DSM 登录令牌走完 API。`0004` 改用原生 DSM 浮动窗口，
   `0005` 调整 DSM 风格并加入监听地址快捷项。未做真实浏览器中的人工视觉验收。
4. **打包与生命周期（完成主要项）**：已生成自包含自用 SPK，升级/全新安装/卸载/再次安装
   均通过；图形化 Package Center 安装向导与 DSM 7.0 仍需在人工/兼容性验收中确认。

后续优先级：在有条件的真实客户端电脑上验证局域网/公网路径；由管理员在 DSM 桌面实际打开
应用检查布局、复制和扫码；在 DSM 7.0 上做最小安装/登录验证；按需补并发与浸泡测试。

主要风险及对策：DSM 小版本间桌面集成或管理员查询行为差异——先做双版本探针，不依赖私有
接口则不承诺未测版本；上游二进制在目标内核或 CPU 上不运行——把实际启动与互操作测试放在
第一位，不只看 ELF 名称；自用未签名 `.spk` 的手动安装提示或 DSM 信任级别限制——在目标
设备记录实际安装流程，作为自用安装前提，不把提交商店或取得商业签名作为目标；实机可用
内存有限导致资源或日志失控——只带必要二进制、静态 UI、有界日志和缓冲区并实测。

## 11. 已确认决策与实施前提

已确认的产品决策：

1. 套件仅自用、通过 Package Center 手动安装，不提交 Synology Package Center 发布，不做
   商店签名、发布者账号或审核准备。手动安装时按目标 DSM 的实际提示确认信任该 `.spk`。
2. 最低系统为 DSM 7.0，`os_min_ver="7.0-40000"`；兼容性声明仍只覆盖实际测试过的版本。
3. 卸载默认清除套件配置、密码、分享链接、日志和运行状态，不保留数据。
4. 用户界面只提供简体中文，不做英文回退或其他语言切换。
5. 随附 shadowsocks-rust v1.25.0 使用 MIT License，交付时保留许可证和版权声明。
6. v1 的产品范围沿用第 2.2 节：单实例、仅管理员可管理、无插件和流量统计等；如需扩展，
   在实现开始前调整范围，实施中不悄然增加。

最终 v1 已实现并交付：设备仍为 DSM 7.4.1-90080（smallfix 2），最终包
`ShadowsocksRust 1.0.0-0011` 已升级为运行状态，**保留用户已保存并启用的配置**。测试用
配置、日志、随机密码、临时管理员账号和远端测试目录均已清除。剩余未完成的是 3.5/9.3 节列出的
外部网络、真实视觉、DSM 7.0、整机重启和长期压力验证，而不是 v1 的核心服务功能。

## 12. 参考资料

- Synology，[What kind of CPU does my Synology NAS have?](https://kb.synology.com/en-global/DSM/tutorial/What_kind_of_CPU_does_my_NAS_have)（DS218play 的 CPU、ARMv8 与套件架构 `rtd1296`）。
- Synology Package Developer Guide：[Desktop Application](https://help.synology.cn/developer-guide/integrate_dsm/desktopapp.html)、[Application Config](https://help.synology.cn/developer-guide/integrate_dsm/config.html)、[Application Authentication](https://help.synology.cn/developer-guide/integrate_dsm/web_authentication.html)。
- Synology Package Developer Guide：[Necessary Fields](https://help.synology.cn/developer-guide/synology_package/INFO_necessary_fields.html)、[Optional Fields](https://help.synology.cn/developer-guide/synology_package/INFO_optional_fields.html)、[Privilege Config](https://help.synology.cn/developer-guide/privilege/privilege_config.html)、[scripts](https://help.synology.cn/developer-guide/synology_package/scripts.html)。
- Synology，[What third-party packages are supported on DSM 7.0?](https://kb.synology.com/en-global/DSM/tutorial/supported_third_party_packages_beta)（DSM 7 对未签名包请求 root 的限制）。
- SynoCommunity，[Architectures](https://github.com/synocommunity/spksrc/blob/47bf35fac7e0b4a0a7833f95466e0fcdf40d0247/docs/reference/architectures.md)（`rtd1296` 属于 `ARMv8_ARCHS`，通用构建架构为 `aarch64`）及 [DS218play 上 DSM 7 aarch64 套件的运行记录](https://github.com/SynoCommunity/spksrc/issues/4792)。
- shadowsocks-rust，[上游项目与配置说明](https://github.com/shadowsocks/shadowsocks-rust)、[v1.25.0 MIT License](https://github.com/shadowsocks/shadowsocks-rust/blob/v1.25.0/LICENSE)；具体行为以随附 v1.25.0 二进制和实机测试为准。

上述资料用于确定套件结构、字段与权限设计；DSM 的实机行为、上游二进制在本机上的表现以及
本说明中的性能目标，均不能由文档阅读代替验收测试。
