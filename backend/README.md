# Zafiro JP 设备注册

Android 在首次引导或设置中的 MCP 服务页提供独立 JP 开关。首次将管理页生成的凭据填入配对栏再开启。成功后保存在 noBackupFilesDir，普通设置导出不包含它。默认关闭，进程重启或网络断开后需要手动重新开启。旧的本地 MCP 服务不受影响。

## 通信和权限

- 手机使用配对的 IPv4 直连 443，保留 zafiro.qiaoidea.site 的 TLS 证书验证和 SNI。无需 USB、Tailscale 或手机入站端口。
- 每个 ID 对应独立随机密钥，服务端保存 SHA-256 摘要。同一个 ID 仅允许一条连接。凭据仅在创建时显示，泄露后应撤销并重新配对。
- 手机每 12 秒 ping，服务端读超时 40 秒。JP 在 zafiro-devices 工作区部署 streamhttp 服务，手机断开后请求注销。管理员可在 https://device.qiaoidea.site/devices/ 登录、添加设备和撤销配对。刷新查看心跳时间。
- 管理和设备连接经 Nginx 转发到 127.0.0.1:18793。MCP 上游仅在 127.0.0.1:18792/mcp/{id}，现有网关只监听 127.0.0.1:8091。网关密钥不发给手机。
- 通过 /stream?workspaceId=zafiro-devices 建立 MCP 会话。先 tools/list 再按返回名称调用。JP 按首个下划线拆路由，服务名将 ID 中的下划线替换为连字符。
- 唯一允许的请求为 device_status，返回型号、SDK 和开机毫秒数。没有点击、截图、输入、文件访问和任意命令执行能力。

## 部署与回滚

在 backend 目录运行 go test -race ./... 和 go vet ./...。用 CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -o bridge . 构建。将 bridge、devices.html 和 nginx.inc 部署到 /opt/zafiro-jp，使用独立无登录用户 zafirojp。该用户需要读取 admin（本机网关密钥）、ip（公网 IPv4）、login.bcrypt（用 htpasswd -nB -C 12 生成的单行用户名和 bcrypt 摘要），只允许写 devices 子目录。配置和密钥不得提交。安装 zafiro-jp.service，在 zafiro.qiaoidea.site 的 TLS 虚拟主机内 include /opt/zafiro-jp/nginx.inc，将 device.conf 安装到 Nginx conf.d，nginx -t 后重载。管理页面仅接受匹配的 Origin，变更域名需同步更新客户端和后台。

停用前先关闭各手机开关，确认网关对应工作区已注销服务。停止 zafiro-jp，移除专用 include，检查并重载 Nginx。异常退出或网关不可用时需检查残留注册。设备凭据文件保留到管理员撤销。此版不自动恢复失联会话。

## 验证

Android 运行 :app:assembleDebug 和 :app:testDebugUnitTest。若同一 JVM 出现其他测试残留，使用 --init-script backend/isolated-tests.gradle 每 15 个类重启测试进程。已在 Pixel 9 和一个模拟客户端并发验证，分别读取实时状态，撤销模拟客户端后重连返回 401，Pixel 保持在线。关闭 Pixel 开关后确认离线。

## 快速接入指南

公开文档的唯一内容源为 [quickstart.md](quickstart.md)。在 backend 目录执行以下命令，将生成的 HTML 和原始 Markdown 一起部署到 /usr/share/nginx/zafiro-docs/。仅文档更新无需重启后端。公开文件不得包含真实设备信息、地址凭据或密钥。

```sh
pandoc --from=gfm --to=html5 --template=guide.template --syntax-highlighting=none quickstart.md -o /tmp/quickstart.html
```
