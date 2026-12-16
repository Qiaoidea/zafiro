# Zafiro 设备接入指南

手机用户从第 1 步开始。要让 Codex 或其他 Agent 调用手机，请看[Agent 使用指南](https://device.qiaoidea.site/agent-guide)，里面有可直接复制的任务示例。可申请读取设备状态或触发固定识别提示。

## 1. 在后台配对

1. 登录[设备管理](https://device.qiaoidea.site/devices/)，在「添加设备」输入唯一 ID，例如 `phone_01`。可用 1 至 24 位小写字母、数字和下划线。
2. 点击「生成配对凭据」。把完整的一行凭据交给目标手机，格式为 `IPv4:设备ID:设备密钥`。每台设备单独生成，同一个 ID 同时只允许一条连接。
3. 此时列表显示「离线」是正常的。凭据只显示一次，撤销前持续有效。不要把凭据发给 Agent、贴进工单或写进仓库。遗失或泄露时，先撤销再重新配对。

## 2. 在手机上注册

1. 使用带有 [JP 网关功能的 Zafiro 版本](https://github.com/Qiaoidea/zafiro/tree/feature/mcp-gateway)。首次引导可直接点「JP 网关」，已完成引导则进入「设置 → MCP 服务」。
2. 在「首次配对凭据」粘贴完整内容，打开「注册到 JP」。原有的「启用 MCP 服务」开关可以保持关闭。手机通过公网 IP 直连，无需 USB 或 VPN。
3. 手机提示「已注册」后刷新管理页，确认对应 ID 在线、最近心跳更新。时间以 UTC 显示。
4. 关闭开关可停止本次连接并保留配对。成功保存后，下次只需打开开关。进程重启或断网后需手动重新开启。要永久撤销，在管理页点该设备的「解绑」。

## 3. 其他终端接入

从[项目分支](https://github.com/Qiaoidea/zafiro/tree/feature/mcp-gateway/backend)获取 provider.py，在 Python 3.10+ 的虚拟环境中运行以下命令。为此终端单独配对，在提示时输入凭据。

```sh
python3 -m pip install websockets==16.0
python3 provider.py --start
```

默认不注册。前台运行时只提供 identify_device，在终端打印固定提示。按 Ctrl+C 停止，后台解绑会使凭据失效。

## 4. 同意 Agent 使用

在[授权管理](https://device.qiaoidea.site/devices/#agents)核对申请编号、用途、设备和工具。名称由申请者填写，需另行核实身份。批准后申请方可领取一次令牌。可随时撤销单个授权，也可解绑整台设备。详见 [Agent 使用指南](https://device.qiaoidea.site/agent-guide)。
