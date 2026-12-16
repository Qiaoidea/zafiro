# Zafiro 设备接入指南

手机用户从第 1 步开始。要让 Codex 或其他 Agent 调用手机，请看[Agent 使用指南](https://device.qiaoidea.site/agent-guide)，里面有可直接复制的任务示例。当前只支持查询设备型号、Android API 级别和开机时长。

## 1. 在后台配对

1. 登录[设备管理](https://device.qiaoidea.site/devices/)，在「添加设备」输入唯一 ID，例如 `phone_01`。可用 1 至 24 位小写字母、数字和下划线。
2. 点击「生成配对凭据」。把完整的一行凭据交给目标手机，格式为 `IPv4:设备ID:设备密钥`。每台设备单独生成，同一个 ID 同时只允许一条连接。
3. 此时列表显示「离线」是正常的。凭据只显示一次，撤销前持续有效。不要把凭据发给 Agent、贴进工单或写进仓库。遗失或泄露时，先撤销再重新配对。

## 2. 在手机上注册

1. 使用带有 [JP 网关功能的 Zafiro 版本](https://github.com/Qiaoidea/zafiro/tree/feature/mcp-gateway)。首次引导可直接点「JP 网关」，已完成引导则进入「设置 → MCP 服务」。
2. 在「首次配对凭据」粘贴完整内容，打开「注册到 JP」。原有的「启用 MCP 服务」开关可以保持关闭。手机通过公网 IP 直连，无需 USB 或 VPN。
3. 手机提示「已注册」后刷新管理页，确认对应 ID 在线、最近心跳更新。时间以 UTC 显示。
4. 关闭开关可停止本次连接并保留配对。成功保存后，下次只需打开开关。进程重启或断网后需手动重新开启。要永久撤销，在管理页点该设备的「撤销配对」。

## 3. Agent 查询已授权设备

使用已获授权的 JP MCP 连接和 Streamable HTTP 协议。管理页用于配对，不能作为 MCP 地址。Agent 无需设备密钥或管理页密码。

- 工作区为 `zafiro-devices`。在配置好的网关基址后使用 `/stream?workspaceId=zafiro-devices`。
- 由运行环境提供网关认证。缺少授权连接时，请管理员配置，勿向用户索取明文密钥。
- 建立会话后，按顺序执行初始化、列举工具和调用。MCP SDK 通常会自动处理初始化及会话头。设备刚上线但列表未更新时，重新建立会话。

以下示例使用虚构的设备 ID `phone_01`。先列举工具。

```json
{"jsonrpc":"2.0","id":1,"method":"tools/list","params":{}}
```

确认目标 ID 对应的工具存在后，使用列表返回的完整名称。只查询用户指定的设备。目标不明确时先询问，不要自动选择第一台在线设备。

```json
{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"zafiro-phone-01_device_status_phone_01","arguments":{}}}
```

结果中的 `result.content[0].text` 是 JSON 字符串，解析后示例如下。

```json
{"model":"Example Phone","sdk":36,"uptimeMs":123456}
```

`sdk` 是 Android API 级别，`uptimeMs` 是本次开机后的毫秒数。查询不包含屏幕内容，也不支持远程点击、输入或命令执行。

## 4. 常见问题

- **注册失败**　核对配对凭据是否完整、网络是否可达、系统时间是否正确，确认同一 ID 未在其他设备登录。
- **页面一直显示在线**　先刷新页面。心跳间隔为 12 秒，意外断线后服务端最多需要约 40 秒判定超时。
- **能看到设备但找不到工具**　确认设备在线，工作区正确，再新建 MCP 会话并执行 `tools/list`。服务名前缀中的下划线会变成连字符，工具后缀保留原 ID。
- **查询超时或返回错误**　核对手机的注册开关和最近心跳。没有实时结果时，应报告暂不可用，不要把缓存值当作新结果。

[返回设备管理](https://device.qiaoidea.site/devices/) · [原始 Markdown](https://device.qiaoidea.site/quickstart.md)
