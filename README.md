# FRP 管理器 (frpcmgr) — Synology DSM 7.2+ 套件

参考 Windows 端 **frpmgr** 设计的群晖 DSM 7.2+ 原生 `frpc` 客户端套件，支持在 DSM 桌面弹窗中管理多个独立的云端 TOML 配置文件，并且**所有已启动的 TOML 配置以独立 `frpc` 进程同时运行生效**。

## 安全与架构设计

- **仅限 DSM 桌面弹窗访问**：采用 DSM `legacy` 窗口模式，点击主菜单图标或套件中心「打开」后在 DSM 桌面内以独立浮窗打开（可最小化、最大化、拖拽缩放），不再跳出全屏新标签页。
- **不监听任何 IP/端口（零端口暴露）**：后台守护进程仅监听权限为 `0600` 的本机 Unix Domain Socket（`/var/packages/frpcmgr/var/frpcmgr.sock`），不开放任何 TCP/UDP 监听端口，无法通过 `NAS_IP:端口` 直接访问。
- **严格 DSM 管理员会话认证**：所有页面与 API 请求均经由 DSM 内置 Web 服务（`/webman/3rdparty/frpcmgr/index.cgi`）转发，每次请求均调用群晖官方 `/usr/syno/synoman/webman/modules/authenticate.cgi` 校验登录态与 `SynoToken`，并限制仅 `administrators` 组管理员可访问，未登录直接返回 `403`。
- **DSM 7.2+ 低权限合规**：以套件专属用户 `frpcmgr` 运行（无需 root），配置保存在 `/var/packages/frpcmgr/var`，升级套件不丢配置。

## 核心特性

- **多云端配置同时生效**：左侧列表可新增、导入、切换、删除多个云端节点配置（每个节点对应标准 `.toml` 文件），每个配置独立启停、互不干扰。
- **TOML 原生编辑 + 语法校验**：支持 Tab 缩进、`Ctrl+S` 保存、一键插入 TCP/UDP/HTTP/HTTPS/STCP 模板，并直接调用真实 `frpc verify` 校验语法。
- **代理列表概览**：自动解析 TOML 中的 `serverAddr`、`protocol` 与 `[[proxies]]`，以清晰表格展示所有映射。
- **开机自启 & 断线守护**：每个配置可单独开启「开机自启」；进程意外退出自动退避重连。
- **实时日志 & 免重装升级 `frpc`**：按配置查看/清空/下载日志；可在「选项」页上传自定义 `frpc` 二进制。

## 安装方法 (Synology DSM 7.2+)

1. 根据群晖 NAS 的 CPU 架构选择 `dist/` 下对应的 `.spk` 安装包：
   - **x86_64**（Intel / AMD 机型）：`frpcmgr-1.1.0-0002-x86_64.spk`
   - **armv8**（ARM64 机型）：`frpcmgr-1.1.0-0002-armv8.spk`
2. 打开 DSM **套件中心** -> 右上角 **手动安装** -> 上传 `.spk` 文件完成安装。
3. 在 DSM 桌面主菜单点击 **FRP 管理器** 图标即可在 DSM 内弹窗打开，**无需在防火墙放行任何额外端口**。
