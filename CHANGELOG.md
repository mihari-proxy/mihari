# Changelog

本文件记录 Mihari 每个版本的变更。版本遵循 [语义化版本](https://semver.org/lang/zh-CN/)。

## [Unreleased]

## [v0.9.8] - 2026-12-06

### Added

- System → Configuration Overrides 支持实例级 DNS 覆写和有序 YAML 片段。启用的片段按顺序应用，再应用显式表单值；可预览来源及差异，整份草稿校验后保存。刷新或切换订阅、重启后会重新应用已保存的覆写（#382、#383、#385）。
- TUI 和 `mihari proxy-auth` 支持继承、配置或关闭代理认证，以及按 CIDR 设置免认证规则。TUI 可预览候选配置，默认遮罩密码（#358、#362、#373）。
- System → Maintenance 增加 Reset Mihari Data。先预览清理范围并确认两次，再清除业务数据并返回 Setup；保留安装程序、服务、已下载组件及日志（#358）。
- System → Network 增加 Allow LAN 开关，默认关闭。使用非回环 Mixed 监听地址前须开启，关闭前须先将 Mixed 改回回环地址。代理认证策略独立管理（#378）。

### Changed

- F4 增加 Performance 设置，可控制控制器归属探测和观测结果复用时长。TUI 按页面需求独立刷新快照，减少重复的系统探测和内核二进制校验（#365、#370、#371）。
- DNS 编辑器将用途、YAML 键和覆写模式并列展示；模式菜单原位展开，预览定位到所选字段。YAML 片段支持按序浏览、从文件导入和全宽编辑，多行草稿可切换预览后回到原光标位置（#383、#385）。

### Fixed

- 修复监听端点变更后的启动降级、绑定地址丢失及后台状态更新引发的保存冲突。端点保存后，满足权限和服务归属条件时自动重启服务并恢复连接（#354、#355、#356、#361）。
- 修复无桌面会话时系统代理的降级处理与提权服务操作提示，兼容 systemd 全局 `service.d` drop-in（#377、#380）。
- 修复 TUI 首次打开时加载动画停在首帧的问题，并统一加载提示颜色；侧栏支持方向键首尾循环，修正窄屏认证与订阅布局、selector 延迟显示和空选择提示（#360、#363、#374、#375、#384）。
- 统一固定 GitHub 资源触发限流时的提示（#353）。

### Upgrade notes

- CLI/TUI 与 daemon 请配套升级。升级前，若已配置非回环 Mixed 地址且 Allow LAN 关闭，请先改回回环地址，或在停机时明确配置 `allow-lan: true`（#378）。
- 回退至 v0.9.7 前，请将 DNS 字段恢复继承、删除全部 YAML 片段（含停用项），并用 `mihari proxy-auth reset --yes` 清除实例认证设置。将 Mixed 改回回环地址后关闭 Allow LAN，将 F4 Performance 恢复默认，并完成未结束的业务重置与 Setup；也可停机恢复兼容的完整备份。
- 整合包沿用已锁定的 mihomo v1.19.30 和 GeoIP 输入。继续提供 darwin 构建，macOS 仍在正式支持范围之外。

## [v0.9.7] - 2026-10-14

### Added

- 支持本地 YAML 订阅来源：CLI `sub add NAME --file PATH`、`sub set ID --file PATH`，以及 TUI Subscriptions / Setup 的 URL / Local file 开关。daemon 读取并缓存原始主 YAML，支持手动与定时刷新；本地相对文件引用按成功读取时的实际源目录解析（#337）。
- 核心安装、更新、重装和切换通道展示下载字节与进度；CLI 与 TUI 共用操作进度，普通控制请求默认超时放宽到 60 秒（#333）。
- 完整卸载遇到与安装程序字节不匹配的普通 PATH 命令文件时，CLI 单独询问是否删除；拒绝后仍清理其他目标，但返回 `invalid_state` 且不报告完全卸载成功。非交互或 JSON 模式可使用 `--delete-unmatched-command` 明确同意；TUI 默认保留，并说明未完全清理（#332）。

### Changed

- 新建远程与本地订阅均先获取、校验，再创建；初次获取或校验失败不留下条目。检测到文件引用时默认取消确认，非交互 / JSON 模式须提供 `--allow-file-references`（#337）。
- 核心下载与安装不再另设固定超时，仍响应调用方取消或更短的 deadline；订阅下载超时保持原有规则（#327, #333）。

### Fixed

- 补齐核心操作的进度动画，以及 Mihari 更新下载、校验和替换阶段的状态动画；重定向输出使用普通状态行（#335）。
- 区分已确认写入系统剪贴板和仅发给终端的 OSC 52 复制请求，避免后者误报复制成功（#329）。
- Linux 未提权且无法识别端口占用者时，System 页面显示 Needs admin（#328）。
- 补齐 macOS 服务定义与重启恢复的解析验证，并增加全平台隔离安装 / 卸载端到端 CI（#334）。
- 修复 WireGuard 内联私钥被误当本地文件路径的问题，并拒绝包含 NUL 的来源路径（#342）。
- 缓存已替换但后续写入报错时恢复旧缓存；新建失败清理孤立缓存，保持 YAML、目录元数据和 catalog 一致（#342）。
- F2 复制在后台执行，关闭或切换记录仍保留已请求的 OSC 52 动作与历史提示；Linux sudo 复制使用固定系统 helper 路径，并优先正确的 Wayland socket，只在唯一可用时回退（#342）。
- 卸载预检失败沿用 invalid_state 和诊断出口，确认弹窗转义控制字符；进度轮询的响应清理失败不再重复记录诊断（#342）。

- 新增或刷新订阅的 catalog 提交与补偿同时失败时，核对实际落盘状态并保留匹配的缓存、来源目录和内存快照（#345）。
- 已单独确认的 PATH 普通命令位于数据根内时可正常完整卸载；实际删除前再次复核文件类型，删除失败仍保持原有部分卸载错误语义（#345）。
- 错误详情复制在后台执行，OSC 52 提示保留弹窗操作行；Linux 剪贴板执行有截止时间，取消时终止所属进程组；窄屏订阅来源字段分行显示（#345）。
- 核心安装进度在重定向 stderr 时使用普通文本行；本地文件 URI 同时拒绝空查询、空片段及未转义的分隔符（#345）。
- 全平台安装测试与清理入口在任何系统操作前验证 GitHub-hosted runner 标记，防止工作站误执行（#345）。

- 完整卸载时保留清理根内未获单独删除同意的 PATH 普通命令文件及必要父目录，其余目标继续清理；`--force` 不替代单独确认（#348）。
- Setup 按每一步提交的目标执行，正常后台状态更新不再使核心安装、订阅导入等步骤报 `State changed`；新添加或显式刷新的订阅在同一步中启用，保留其他订阅和此前成功步骤（#350）。
- 复用已有核心前校验当前生成配置；补齐 setup 订阅补偿的缓存与目录配对，回滚无法确认时阻止后续修改、停止核心并给出诊断与 daemon 重启指引（#350）。

### Upgrade notes

- CLI/TUI 与 daemon 应同步升级并重启 daemon。`/v1` 可选增加操作进度、`allow_file_references` 与 `execution_mode` 请求字段、派生 `source_type=file` 及 `setup-target-v1` 能力声明，既有 schema、JSON envelope、错误码与退出码保持。
- 本地来源保存在现有 `url` 字段中（规范 `file:` URI），catalog 可增加 `cache-base-dir`；含本地条目的 catalog 不保证旧版本可读，降级前需移除本地条目或恢复兼容的完整备份。
- daemon 按自身权限读取本地 YAML；校验与运行通过 `SKIP_SAFE_PATH_CHECK=true` 允许任意文件引用路径，仍受操作系统权限限制。仅主 YAML 被缓存；外部引用文件不复制、不备份，原生 watcher 独立于订阅刷新开关，主 YAML 回滚不能恢复外部文件。
- 整合包沿用已锁定的 mihomo v1.19.30 与 GeoIP 输入。macOS 仍不在正式支持范围，darwin 安装包继续发布。
- 日志、导出与本地错误详情仍不脱敏。

## [v0.9.6] - 2026-10-07

### Added

- 增加实例级出口网卡选择：CLI `egress` 与 TUI System 的 Outbound Interface Override 可按网卡名覆盖订阅里的接口绑定，或切回自动；选择在切换订阅后保留（#298, #303）。
- 代理页支持自动测速，并可配置测速并发（默认 5，上限 50）。Page Settings 默认展开，支持全部折叠、Tab 切换焦点区，保存设置时展示徽章并统一检查动画（#293, #297, #305, #307, #308）。
- 订阅详情增加操作入口，并优化字段交互（#300）。
- Proxies 展示连接规则；Logs 支持快速翻页，并保存页面上的级别选择（#290, #292）。
- 启动时展示系统代理与 TUN 正在应用的状态（#286）。
- 优化 Web GUI 概览，并为面板操作展示进度（#285）。
- 统一 mihomo 的 stable/alpha 更新规则：在线安装绑定本次解析到的官方资产，提供 SHA-256 时必须校验。更新失败时恢复旧核心、原通道和运行意图。新增 `core reinstall` 与 TUI Reinstall core，按更新前的通道重装官方最新版，并保留配置和订阅（#284）。
- 进入 System 时在后台检查内核与面板版本并标明可用更新，检查不阻塞页面；高亮当前出口模式（#302, #306）。
- 完整卸载额外删除一个与安装程序字节相同的 PATH 命令文件。目录来自 `MIHARI_BIN`，未设置时使用安装器默认目录（#316）。
- macOS 安装前说明支持不完整，并要求确认后才继续。README 的正式支持范围是 Windows 和 Linux，darwin 安装包仍然发布（#310, #315）。
- 安装结束时明确提示成功或失败，进行中显示步骤和已用时间（#314, #319）。

### Changed

- 空机器上的整合包安装改为由通道索引授权包内二进制（#311）。

### Fixed

- 将更新后的旧文件清理延后到后续启动，避免更新进程仍占用这些文件（#282, #299）。
- 整合包安装接受两行核心通道；缺少 `data/bin/mihomo.provenance.json` 属于预期结果（#312, #313）。
- dev 通道安装只读取最新 10 条 GitHub release，避免空机器上的 release 列表超过 1 MiB（#309, #318）。
- 节点名称可以换行，同一行卡片保持等高（#301）。
- 调整订阅列表列宽，并改为整行高亮（#295）。
- 启动期间等待核心身份就绪后再判断端口归属，修复重启后的误报（#287, #288）。

### Upgrade notes

- CLI/TUI 与 daemon 应同步升级。
- 新增本地能力 `egress-interface-v1` 与 `GET/PATCH /v1/egress`，不向 Web gateway 开放。手动模式会把 `egress-interface` 写入 settings；降级到不认识该字段的旧版本前先执行 `mihari egress auto`。
- 保存 TUI 偏好后，`preferences/tui.json` 会写入 `log_levels`，非默认代理设置时还会写入 `proxies`。旧版本会拒绝这些字段；降级前应备份该文件，无法读取时移走它，让旧版本按默认重建。
- 新增 `mihari core reinstall` 与能力 `core-reinstall`。`GET /v1/status` 可增加可选 `startup_network`。
- 完整卸载会多删除一个字节匹配的 PATH 命令文件。普通 `service uninstall` 仍只注销服务并保留数据。
- 整合包捆绑的核心仍是 mihomo v1.19.30。`core update` 与 `core reinstall` 安装官方通道上的更新版本。
- macOS 安装需要确认。正式支持范围仍是 Windows 和 Linux。
- 日志、导出与本地错误详情仍不脱敏。

## [v0.9.5] - 2026-09-17

### Added

- 统一 System Logging 与 mihomo 实际日志级别，保存值覆盖内核配置；Level 改为行内选择确认后再提交，并增加被动 silent（#209, #262, #270）。
- CLI/TUI 统一展示原始错误详情：文本保留分类与原文，JSON 增加可选 diagnostics/warnings；TUI 全局 F2 诊断历史支持滚动、复制与紧凑双区（#197, #264, #271）。
- Conns 改为居中单页详情，并按 Application → Routing → Outbound → Destination 可视化处理链路（#263, #269）。
- 优化 System、Web GUI 与 Rules 布局及详情弹窗；Conns/Rules/Logs 支持 Ctrl+F，已关闭连接历史扩至 5000 条，Logs 级别改为多选筛选（#261, #272）。
- Overview 与 System 展示 daemon/core 启动时刻，以及本次 daemon 生命周期内的核心重启次数（#278）。
- 进入 System / Web GUI 时自动检查内核与面板最新版本（#267）。

### Changed

- TUI 拉取 daemon 快照间隔改为 1 秒（#277）。
- 订阅 AUTO 模式展示为 `PROXY w Fallback to DIRECT`，窄屏必要时隐藏 Mode 列（#260）。

### Fixed

- 修复订阅刷新被 10 秒控制超时提前取消，使 AUTO 来不及直连回退；成功响应正文超时也可触发既有回退（#259, #260）。
- 修复管理员更新时 Windows 用户目录安装的 Binary 版本显示 unknown（#265）。
- 修复 Web GUI 导航间距、方向键跳过 Manage，以及安装过程进度展示（#266）。
- 修复 Overview 速度单位换行截断、Health 成功文案换行，以及从内容区按数字键跳到 Overview 时误入页签（#268, #276, #275）。
- 修复 Web gateway 转发超过 32 KiB 的 mihomo 消息时断连（#271）。
- 放大正式版发布页安装提示（#255）。

### Upgrade notes

- CLI/TUI 与 daemon 应同步升级。
- `GET/PATCH /v1/logging` 新增可选 `core_level`、`sync_state`、`sync_message`；保存级别新增 silent。降级前应切回四档并备份配置（#262）。
- CLI `--json` 可增加 diagnostics/warnings；`/v1` 增加可选诊断字段与本地历史端点。旧客户端忽略未知字段（#264）。
- 新增只读 `GET /v1/core/version-check` 与 `GET /v1/panels/{id}/version-check`（#267）。
- 日志、导出与本地错误详情仍不脱敏，分享前须自行检查并移除敏感内容（#240, #264）。

## [v0.9.4] - 2026-09-15

### Added

- 支持通过 TUI、CLI 与受支持的 Web 面板切换 Rule / Global / Direct 运行模式，持久保存全局模式和各订阅的 GLOBAL 出口；切换保留既有连接（#236）。
- TUI 订阅详情支持编辑名称、URL、刷新间隔、自动刷新和拉取代理。修改 URL 后保留旧缓存至新源刷新成功，修改间隔后独立重置刷新调度并标记过期（#241）。
- Proxies 页增加当前组选中节点定位入口，完善 GLOBAL 候选定位、Routing 焦点提示及已选节点反馈（#239, #244, #247, #250）。

### Changed

- 改进首次 setup 向导的步骤、进度与错误详情展示，支持中断后检查已保存状态、失败重试和启动端口冲突恢复（#233）。
- 文件日志、快照与导出保留原始错误链，不再脱敏；诊断正文限 256 KiB，超限明确标记，导出界面提示日志可能包含凭据、URL、路径及配置片段（#240）。
- 优化订阅详情与添加表单布局、订阅表格列宽和更新确认弹窗；更新确认保留非标准本地版本标识（#237, #245, #251）。

### Fixed

- 修复 provider 节点测速，支持 provider 专用接口、重名提示及瞬时故障重试；读取持续失败时保留旧列表并提示 Stale data，补齐 mihomo HTTP 与 WebSocket 失败诊断（#235）。
- Windows 更新使用同一用户的非管理员令牌探测用户目录内已安装版本，修复默认 AppData 安装位置显示 unknown 的问题（#246）。
- 修复 TUI 更新等待动画、测速卡片换行与更新检查失败日志缺失（#249, #250, #251）。
- 修复 Unix 专用 Geo 资源上限的平台编译约束，以及 CI 并发日志初始化和取消场景的偶发失败（#238, #248）。

### Upgrade notes

- CLI/TUI 与 daemon 应同步升级。订阅缓存和刷新调度新增持久字段，旧版本无法直接读取新格式；升级前应在停机状态备份完整业务数据，降级时恢复兼容备份（#241）。
- 日志及导出包含未经脱敏的原始诊断，分享前须自行检查并移除敏感内容（#240）。

## [v0.9.3] - 2026-09-11

### Added

- Linux/macOS 默认改用机器级数据根（`/var/lib/mihari`、`/Library/Application Support/mihari`），控制入口按进程身份校验，TUI 日志按用户隔离。Windows 与显式 `MIHARI_DATA` 私有实例保持原布局（#211）。
- 安装与自更新在目标版本低于当前版本、或无法可靠判断版本时，先展示兼容性风险并要求确认，再校验替换预览（#193, #222）。
- TUI/CLI 测速使用内核配置的 test URL，不再写死 gstatic；省略 URL 时由 daemon 回落到 mihomo `testUrl`（#204, #210, #225）。
- TUI System 页与 CLI 增加全量卸载：注销服务并删除预检通过的受管文件；TUI 先列出将删除的文件夹并确认两次。普通 `service uninstall` 仍只注销服务、保留数据（#194, #226, #227, #229）。

### Fixed

- 修复 systemd 在 auto-restart 等待期间把服务判为未知状态，阻塞查询与恢复（#212）。
- 在线安装事务改为执行已校验的新版二进制，避免旧入口继续启动（#213）。
- 修复首次启动残留事务标记被当成既有数据，导致迁移失败、旧二进制无法替换（#214）。
- 订阅配置校验失败时保留原有 API 错误分类（#215）。
- 修复 Unix 订阅更新与回滚时的配置重载（#219）。
- 修复发布页安装通道与使用提示（#221）。
- 完善操作关联日志与错误链诊断（#223）。
- 提升 prerelease 安装建议可见性（#224）。
- 修复 Windows Program Files 安装因 TrustedInstaller 权限被跳过版本探测（#228）。

## [v0.9.2] - 2026-09-06

### Added

- 增加 daemon、TUI 与 mihomo 文件日志，支持日志轮转、凭据脱敏和跨进程安全写入（#198）。
- 增加 Logging 控制面与 TUI System 页配置，可调整日志级别、单文件大小和保留文件数（#199）。
- TUI Logs 与 System 页增加日志导出入口，支持按时间范围导出经过再次脱敏的 ZIP；分享前仍需检查节点名、域名/IP 和流量信息（#200）。

### Fixed

- 优化日志配置与导出交互，修复 Windows 升级后的日志目录权限迁移（#202）。
- 修复 Windows SYSTEM 身份解析导致的后台服务启动失败（#203）。
- 日志导出路径复制后显示成功反馈（#205）。
- 允许从 main 手动部署 GitHub Pages（#192）。

## [v0.9.1] - 2026-08-31

### Added

- TUI 增加 `?` 快捷键帮助页，并按当前页只展示相关快捷键（#162, #178, #181）。
- TUI Overview 账本展示系统代理 / TUN 动作与结果（#159, #179）。
- 增加 GitHub Pages 落地页，并改写 README 首屏以提高 `mihomo` / CLI / TUI 可发现性（#150, #182）。

### Fixed

- TUI System 页内容超界时按焦点滚动，避免底部行不可达（#180）。

## [v0.9.0] - 2026-08-26

### Added

- 建立 `dev` 集成分支与 canonical `vX.Y.Z-dev.N` GitHub prerelease：固定源 commit，发布精确 14 个 assets，且不改写稳定 `/releases/latest`（#115, #120）。
- 增加 Mihari 应用通道 `main` / `dev`：安装脚本、CLI `self channel`、TUI System 页可跟踪正式版或预发布；`dev` 安装与自更新解析 canonical prerelease，默认 `main` 行为不变（#125, #137）。
- 预发布通道使用独立 AList index；离线安装 `--channel dev` 读取 `/mihari-release/mihari-dev/index.txt`，稳定 index 与默认安装入口不变（#126, #128）。
- TUI Web GUI 摘要区增加强制刷新缓存提示（`Ctrl+Shift+R`）；文案为英文且无特殊着色（#144, #145）。

### Changed

- all-in-one 发版只消费仓库内已审核的 `release-inputs.lock.json`，并以 `-buildvcs=false -trimpath` 构建，相同输入可逐字节复现（#124）。

### Fixed

- TUN 冲突探测在 Core PID 缺失或过期时，仍按控制器口占用、父进程与核心映像路径扣除本实例 mihomo，避免把自身识别为外部冲突（#114）。
- Windows PowerShell 5.1 下 GitHub 在线安装能正确解析 Releases 列表并选出 canonical `vX.Y.Z-dev.N`（#139）。
- 从 `dev` 切回 `main` 时，当前二进制新于正式 latest 显示为 `ahead`，不再误报可更新（#141）。

## [v0.8.2] - 2026-08-18

### Fixed

- Windows TUN 冲突探测忽略 Down 状态的残留 Wintun 网卡，避免孤儿适配器显示为 Conflict（#111）。

## [v0.8.1] - 2026-08-18

### Fixed

- TUI System 页改为始终单列，避免宽屏双列截断端口 URL 与 Network 状态（#106）。
- TUI 侧栏 compact 宽度下 Overview 页签不再换行（#106）。

## [v0.8.0] - 2026-08-18

### Added

- TUI System 页增加 Ports Config：可改 Mixed / Controller / Web 端口；占用按 PID 显示 Owned 或 Occupied by name (pid)；宽屏双栏（#101）。
- `GET /v1/status` 增加可选 `pid` 字段（加法，不改既有语义）（#101）。

### Fixed

- TUI Overview 双栏卡片不再从词中间截断 Core / Web GUI 数值（#84, #85）。

## [v0.7.5] - 2026-08-17

### Added

- TUI System 页增加 About 分区：项目描述与 GitHub 链接，Enter 用系统浏览器打开仓库（#97）。

## [v0.7.4] - 2026-08-17

### Fixed

- Windows 将 Sparkle/mihomo 的 `Meta Tunnel` 网卡识别为其他 TUN，Enable 在非 force 时走 `tun_conflict` 门控（#91, #92）。
- TUN 冲突分类按本实例内核 PID 与 live `tun.device` 扣除自身，不再按列表第一项盲删（#92）。
- Enable 后核对 mihomo live `tun.enable`；未真正开启则回滚 Desired，并填充已有的 `last_error`（#92）。
- regenerate/reload 成功后仍返回 PATCH 失败，避免 Desired On / Live Off（#92）。

## [v0.7.3] - 2026-08-17

### Added

- 托管端口被占用时，错误 details 在可获得时带上占用进程 PID 与基名（#87）。
- runtime 装配失败但控制通道仍可 listen 时，驻留仅状态降级控制面：`GET /v1/status` 返回 `health=degraded` 与可省略的 `last_error`（#87）。

### Fixed

- Windows 服务在控制通道未能 listen 时不再向 SCM 报 running（#87）。
- TUI 重连页脚展示净化后的连接失败原因；服务状态晚到时补全控制面不可达提示（#87）。
- `mihari status` 在降级时打印 `Error:` 行（#87）。

## [v0.7.2] - 2026-08-14

### Fixed

- TUI proxies 页切换节点失败时显示红色错误提示，成功或发起新选择时清除（#81）。
- TUI Overview 页按 Enter 不再把焦点切到空 content 区，保持 rail 焦点（#83）。

## [v0.7.1] - 2026-08-14

### Fixed

- TUI 连接页 traffic 列固定列宽，避免速率数字变长时被截断（#71, #72）。

## [v0.7.0] - 2026-08-14

### Added

- 自更新在替换二进制前校验同一 Release 的 `SHA256SUMS.txt`；缺失、歧义或摘要不匹配时 fail-closed，不替换旧文件（#73）。
- Panel ZIP 解压增加总展开量、条目数与路径深度上限，并同时核对声明大小与实际写入量（#74）。

### Fixed

- 自更新成功后同步已安装 Windows service 的二进制，避免服务仍运行旧文件（#70）。
- 配置首次初始化改为等待有效设置或创建锁，避免 Windows 高并行下锁队列超时（#73）。
- Panel GitHub 元数据请求在未注入 HTTP client 时使用 2 分钟默认超时（#74）。
- Web gateway 与订阅/GeoIP scheduler 的非取消错误改为可上报，不再静默丢弃（#75）。

## [v0.6.1] - 2026-08-13

### Fixed

- TUI 顶部状态栏上传 / 下载速率改为固定槽宽，避免流量数字变长时字段数量抖动（#68）。

## [v0.6.0] - 2026-08-13

### Added

- AIO 安装脚本支持并发分段下载，并在服务端不支持 Range 请求时自动回退为单流下载（#59）。
- TUI Connections、Rules、Logs 页增加 `当前行/总行数` 指示器，筛选时同步显示匹配结果位置（#63）。

### Fixed

- TUI 切换 mihomo stable / alpha 通道时明确使用用户选定的目标通道，避免错误沿用当前通道（#62）。
- TUI 区分 mihomo 内核流中断与 daemon 控制连接断开：前者仅将对应页面标记为 stale，不再误报全局 daemon 断连（#64）。

## [v0.5.2] - 2026-08-13

### Fixed

- Connections、Rules、Logs 顶部 Controls 当前焦点项与聚焦搜索栏改用白底黑字高亮；内嵌状态/语义色保持原色，搜索光标改用下划线且不再反转背景（#53）。

## [v0.5.1] - 2026-08-13

### Fixed

- 撤销 TUI 选中行固定对比色背景渲染，恢复原有纯反白焦点样式，避免纯白背景被错误显示为灰色（#51）。

## [v0.5.0] - 2026-08-13

### Added

- mihomo 核心 stable / alpha 通道切换：System 页与 daemon 可在两通道间切换核心版本（#48）
- TUN 多实例冲突检测：开启 managed TUN 前检测系统其他 TUN 网卡与其他 mihomo 进程，冲突即拒绝（HTTP 409 / CLI exit 6），可用 `--force` 或 TUI 二次确认覆盖，并按情形给出证据（#45）
- System 页系统代理 / TUN 行拆为状态行 + 动作行：状态行持续显示真实状态（不再被 Done badge 遮盖），动作行承载 toggle 并绑定 pending / Done / Failed；Done badge 约 3s 自动淡出，Failed 保持 sticky（#43）
- TUI 选中行改用对比色背景渲染替代纯反白：焦点行用暗紫背景填充，rules / logs 最宽列获得连续背景，光标一眼可辨（#47）

### Changed

- 订阅配置加载引入分层：`KnownFields` 未知字段报错改为点名具体字段并提示可能为更高版本写入或拼写错误（#49）

## [v0.4.1] - 2026-08-12

### Added

- TUI stale footer 显示最后数据时间 `last observed HH:MM`：daemon 控制连接断开后，footer stale 横幅追加最后一次成功数据推送的本地时间，便于判断屏幕上冻结数据的新旧（#37）

### Fixed

- System 页 daemon / mihomo core 行在控制连接断开后降级显示：保留末值但圆点转黄并追加 `· Stale`,与 Overview core 卡及同页其它行一致（#36）

### Changed

- 仓库根目录整理：install 脚本归入 `scripts/install/`，本地编译产物统一到 `bin/`，社区文档（CONTRIBUTING/CODE_OF_CONDUCT/SECURITY）归入 `.github/`；在线一键安装 raw 地址相应变为 `.../main/scripts/install/install.{sh,ps1}`，AList 离线直链不变（#27, #44）

## [v0.4.0] - 2026-08-12

### Added

- 订阅级代理模式：每个订阅可独立配置拉取代理，失败回退直连（#33）
- TUI System 页自更新 Mihari：在 TUI 内检查 / 下载 / 应用 Mihari 自身新版本（#34）
- onboarding 状态反馈：Setup 流程新增端口预检、本地就绪检测、review 汇总与服务状态展示（#35）
- TUI 数字键 1–8 快捷跳转各 rail 页面（#31）

### Fixed

- Rules 页 Type 列宽自适应，完整显示 `DomainSuffix` / `DomainKeyword` 等长类型名（#30）

## [v0.3.1] - 2026-08-11

### Fixed

- Overview 页对系统代理 desired / owned 状态漂移打标（#22）
- 安装脚本中文乱码修复，新增下载进度显示与安装前确认（#21）

## [v0.3.0] - 2026-08-09

### Changed

- 离线分发去 sign 化 + 适配 AList 深层路径：AList 改为公开分发（关闭签名），所有直链去掉 `?sign=`；`install-aio-remote.{sh,ps1}` 改为硬编码固定公开 `INDEX_URL`（去掉 CI 占位符注入），README 安装命令变为永久固定字面量，复制即用、无需手改。base_path 适配当前 AList 拓扑 `/mihari-release/mihari`，`public_url` 注入 `/public` 中缀以绕过 AList 的 fs/API 路径与 `/p` 下载路由前缀不一致的 quirk。

### Fixed

- 修复国内离线安装命令失效：签名直链全部返回 `sign invalid`（401）。根因为 AList 签名机制在部署层失效；改公开分发后根除（前置：AList 存储关闭签名）。
- 修复 AList 发版文件落点错误 + 上传静默失败：**所有** fs API（get/list/put/mkdir/remove）都把传入路径当相对存储根 `/mihari-release` 解析、再拼一次前缀，导致读（`exists`/`list`）查的是 `/mihari-release/mihari-release/mihari/`、写也落到那里，而 `/p/public` 公开下载用的是逻辑路径 `/mihari-release/mihari/`——三者不一致：v0.3.0 的 `index.txt` 更新了但 bundle 仍指向读路径上不存在的文件。`alist_client._fs_path` 对**所有 fs 操作（读+写）**去掉首段，让读、写、公开下载落到同一处；同时 `upload`/`upload_text` 改为检查 AList body `code`（AList 永远返 HTTP 200，真失败此前被静默吞掉），写失败即报错。

## [v0.2.0] - 2026-08-07

### Added

- all-in-one 整合包：6 平台（linux/darwin/windows × amd64/arm64）离线整合包，内含 mihari 二进制 + mihomo 核心 + GeoIP（Country + ASN），供网络受限环境一键安装（#11）
- AList 国内分发：整合包发布到 AList 网盘的不可变版本目录，配 `index.txt` 路由表与签名直链，墙内用户免 GitHub 访问离线安装（#11）
- 离线安装脚本：`install-aio.sh/.ps1`（安装本地整合包）、`install-aio-remote.sh/.ps1`（从 AList 下载并安装，含 sha256 校验、版本检查、服务停启）（#11）
- release 工作流：新增整合包打包作业、版本闸门（`^vX.Y.Z$`，禁预发布后缀）、条件化 AList 上传（未配置 secrets 时不阻塞 GitHub 发布）（#11）
- retract 工作流：手动撤回致命错误版本（删 AList 版本目录 + 重建 `index.txt` + 删 GitHub release/tag，幂等）（#11）

### Fixed

- 控制平面优雅关闭误报 `context deadline exceeded`：`control/server.Serve` 在关闭预算内未排空在途连接时不再把超时当致命错误传播，消除集成测试在慢速/-race CI 上的 flake（#12）

### Docs

- 新增 [分发方案](docs/distribution.md)：安装入口、AList 布局、`index.txt` 格式、发布顺序、保留策略、撤回流程

## [v0.1.1] - 2026-08-06

### Fixed

- 修复 Windows 上并发首次加载配置时,文件原子替换窗口内的共享违规被误报为错误(`loadSettings` 以文件存在为信号重试,与锁文件兜底逻辑一致)
- 修复 GitHub Actions 的 Node 20 弃用警告:升级 `actions/checkout` v7、`actions/setup-go` v7、`golangci-lint-action` v9、`actions/upload-artifact` v7、`actions/download-artifact` v8、`softprops/action-gh-release` v3
- 修复分支保护 required check `cross-build` 因矩阵展开命名而永远 "Waiting for status" 的问题:新增 fan-in gate job 精确报告该状态
- 修复 `release` 工作流手动触发(workflow_dispatch)只构建不发布的问题

### Docs

- 新增 CHANGELOG.md,发布流程移至 docs/RELEASE.md
- README 标题品牌名统一为大写 Mihari

## [v0.1.0] - 2026-08-06

**初始开源发布**

- 本地守护 daemon：Windows named pipe / Unix domain socket 控制平面，不绑 TCP
- 系统服务支持（Windows Service / systemd / launchd，kardianos/service），不自动提权
- mihomo 内核安装 / 更新 / 重启 / 健康检查 / 崩溃退避重启
- 订阅管理：profile 模型、独立缓存、离线切换、定时刷新、原子配置生成与回滚
- 交互式 TUI：Setup、Overview、Proxies、Connections（本地 GeoIP）、Rules/Providers、Logs、订阅管理、System、Web GUI
- 浏览器面板：zashboard / MetaCubeXD 安装、更新、激活、回滚、打开；loopback Web gateway + 独立访问凭证
- 系统代理管理（Windows 注册表 / GNOME / networksetup）与 TUN 持久化
- GeoIP 本地解析（MMDB 下载、校验、30 天刷新）
- CLI 全命令 `--json` 输出与稳定退出码
- 自更新（GitHub Releases）+ 6 平台无 CGO 预编译发布
