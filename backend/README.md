# Zafiro JP 设备注册

Android 在首次引导或设置中的 MCP 服务页提供独立 JP 开关。首次将管理页生成的凭据填入配对栏再开启。成功后保存在 noBackupFilesDir，普通设置导出不包含它。默认关闭，进程重启需手动重新开启，网络中断自动重试。旧的本地 MCP 服务不受影响。

## 通信和权限

- 手机使用配对的 IPv4 直连 443，保留 zafiro.qiaoidea.site 的 TLS 证书验证和 SNI。无需 USB、Tailscale 或手机入站端口。
- 每个 ID 对应独立随机密钥，服务端保存 SHA-256 摘要。同一个 ID 仅允许一条连接。凭据仅在创建时显示，泄露后应撤销并重新配对。
- 手机每 12 秒 ping，服务端读超时 40 秒。新版 Android 通过 X-Zafiro-Window 声明 5–300 秒的恢复窗口，主动关闭用 4001 结束并清除本机续连标识。其他终端可使用 [Python 示例](provider.py)，只提供固定识别提示。
- JP 在 127.0.0.1:18793 提供注册、管理、申请、领取和按设备隔离的 MCP 接口。旧聚合入口已停用。申请方自报名称，管理员应另行确认申请编号和目标。待审批 24 小时过期，通过时重新计时 24 小时，回执只能领取一次。
- 每次调用检查令牌摘要、设备配对摘要、有效期和工具范围。撤销后不再转发新请求，已送到设备的提示无法撤回。授权记录在后续写入时清理超过截止时间 7 天的条目。
- 设备端通过 WSS /devices/register/{id} 声明 X-Zafiro-Tools（英文逗号分隔），使用 Bearer 配对密钥。收到 registered 后响应约定的无参数工具名并返回单条 JSON。新增工具须在服务端 catalog、请求校验、响应校验、前端和提供方同步实现。基础工具为 device_status 和 identify_device。另有六个可选的小布记忆工具，见接入指南。

## 部署与回滚

在 backend 目录运行 go test -race ./... 和 go vet ./...。用 CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -o bridge . 构建。将 bridge、devices.html 和 nginx.inc 部署到 /opt/zafiro-jp，使用独立无登录用户 zafirojp。该用户需要读取 ip（公网 IPv4）、login.bcrypt（用 htpasswd -nB -C 12 生成的单行用户名和 bcrypt 摘要），需预建 devices 和 access 子目录并仅允许 zafirojp 读写（0700）。配置和密钥不得提交。安装 zafiro-jp.service，在 zafiro.qiaoidea.site 的 TLS 虚拟主机内 include /opt/zafiro-jp/nginx.inc，将 device.conf 安装到 Nginx conf.d，nginx -t 后重载。管理页面仅接受匹配的 Origin，变更域名需同步更新客户端和后台。

部署前备份二进制、模板、指南和 Nginx 配置。重启将断开已连接的设备。回滚前停止服务并保持旧聚合入口关闭，以免跳过审批。保留 devices 和 access 数据。

## 验证

1. 运行 go test -race ./... 和 go vet ./...，覆盖待审批、拒绝、重复领取、过期、持久化、工具隔离、撤销和同名重配。
2. 在根目录执行 ./gradlew -I backend/isolated-tests.gradle :app:testDebugUnitTest :app:assembleDebug。安装后确认 JP 默认关闭。
3. 为手机和终端分别配对并注册，刷新管理页检查设备和工具。分别申请，审批前领取应返回 202，回执访问 MCP 应返回 401。
4. 批准后按指南领取并调用。核对手机状态、手机提示和终端输出。跨设备复用令牌应返回 401，关闭开关后原令牌应返回 503，解绑或撤销后应返回 401。确认另一设备不受影响。

## 公开指南

[设备注册](quickstart.md)和 [Agent 使用指南](agent-guide.md) 各有阅读页和 Markdown 原文。执行 `sh build-guides.sh /tmp/zafiro-docs`，将生成的四个文件一起部署到 /usr/share/nginx/zafiro-docs/。使用 Pandoc 生成静态页。请勿在公开文档中放真实设备数据或密钥。

## Pixel 9 本地虚拟屏验证

2026-12-17 在 Pixel 9 调试版验证。JP 授权仅覆盖 device_status 和 identify_device。下列验证使用手机回环地址的独立 MCP 服务，USB 仅负责转发连接与观察设备，JP 令牌不适用于此入口。

- 前置条件包括用户同意屏幕控制、无障碍服务连接、Shizuku 运行并授权。仅在受信任的测试环境开启本地服务，设置独立 Bearer 凭据。首次请求需要在 Zafiro 主页确认弹窗。
- 每个客户端生成独立随机 UUID v4，小写格式，通过 X-Zafiro-Screen-Session 请求头在整个操作期间复用。此值只区分虚拟屏归属，不能代替鉴权。服务仅在绑定 127.0.0.1 时接受该请求头。无有效标识时 screens.list 只展示主屏，禁止创建和关闭虚拟屏。
- 实测 screens 打开竖屏，find_installed_apps 查找计算器，open 在返回的虚拟屏 ID 启动计算器。screen_operation 读取界面、点按 7 × 8 并检索 56。screenshot 与 view_image 核对结果。第二会话读同一 ID 返回 SCREEN_UNAVAILABLE_IN_SESSION。原会话清空计算器并关闭虚拟屏，复读返回 UNKNOWN_SCREEN。
- 其他工具验证包括 load_skill 读取 phone-use、memory 增改删临时记录、notify 发出本地测试通知。测试后关闭本地服务，移除转发，恢复临时权限。此记录覆盖九个工具的代表性调用，未覆盖全部参数和异常分支。
