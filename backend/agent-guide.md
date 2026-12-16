# 用 JP MCP 查询手机

这份指南适用于 Codex 和其他已获授权的 MCP 客户端。**当前可以实时查询手机型号、Android API 级别和开机时长。** 暂不支持查看屏幕、点击、输入、打开应用或执行命令。

## 可以直接发给 Agent 的任务

把 `phone_01` 换成管理页中的设备 ID。下文的设备和数据都是示例。

> 请阅读 https://device.qiaoidea.site/agent-guide.md ，用已授权的 JP MCP 查询设备 phone_01 的实时状态。只访问这台设备，报告查询时间、机型、Android API 级别和开机时长。如果没有对应工具或调用失败，请说明卡在哪一步，不要改用其他设备或把上次结果当作本次结果。

想判断手机是否刚刚重启，可以再问：

> 请重新查询同一台手机，比较两次的 uptimeMs，说明两次查询之间是否有重启迹象。缺少首次读数时，只报告本次开机时长。

## 1. 先确认连接

- **手机端**　在 [设备管理](https://device.qiaoidea.site/devices/) 核对设备 ID。在手机上打开「注册到 JP」，刷新管理页确认在线。首次配对请看[快速接入指南](https://device.qiaoidea.site/quickstart)。
- **Agent 端**　确认当前客户端已配置 JP MCP。能访问网页不代表能调用 MCP。若已有工具列表，直接进入第 2 步。若没有连接，请管理员在客户端配置下方参数。
- **授权范围**　管理页密码用于网页登录，配对凭据用于手机注册。两者都不能用作 MCP 访问令牌。请通过客户端的凭据管理功能注入授权，不要在聊天、日志或提交中粘贴密钥。

使用 Streamable HTTP。下面是连接参数示意，具体配置字段取决于客户端：

```text
连接名称     jp-devices
工作区       zafiro-devices
URL          <已授权的 JP 网关基址>/stream?workspaceId=zafiro-devices
认证         Authorization: Bearer <由运行环境注入>
```

管理站点不提供公开 MCP 入口。仅在 JP 主机本地运行且已有权限的客户端，可使用网关基址 `http://127.0.0.1:8091`。在自己的电脑上，127.0.0.1 指向自己的电脑。

## 2. 找到指定手机

在 MCP 客户端里刷新工具列表，或调用 SDK 的 `list_tools()`。底层请求示例如下。SDK 通常会自动完成 `initialize`、`notifications/initialized` 和会话管理，无需把 JSON 粘贴到聊天框。

```json
{"jsonrpc":"2.0","id":1,"method":"tools/list","params":{}}
```

以设备 `phone_01` 为例，网关返回的工具全名为 `zafiro-phone-01_device_status_phone_01`。前缀把下划线替换成连字符，末尾保留原 ID。有些客户端还会在最前面加连接名。

**始终使用列表中实际返回的全名**，同时核对连接和设备 ID。不要按机型猜测设备。没有唯一匹配时，停止调用并请用户确认目标。

## 3. 调用并验证结果

在工具面板选择上一步找到的状态工具，参数填空对象 `{}`。设备由工具名指定，无需再传 ID。

```json
{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"zafiro-phone-01_device_status_phone_01","arguments":{}}}
```

成功响应示例：

```json
{
  "jsonrpc": "2.0",
  "id": 2,
  "result": {
    "content": [
      {"type":"text","text":"{\"model\":\"Example Phone\",\"sdk\":36,\"uptimeMs\":7384000}"}
    ]
  }
}
```

先检查顶层 `error` 和 `result.isError`。成功时解析 `result.content` 中的文本 JSON。若客户端已解析，直接读取字段。缺失或无效字段应标注未知。

- `model` 是设备报告的型号。
- `sdk` 是 Android API 级别，不是 Android 大版本号。
- `uptimeMs` 是自本次开机起经过的毫秒数，包含休眠时间。它不是联网时长。两次读取同一设备，后一个值更小通常意味着期间重启过。

可以这样回复用户：

> 在 14:32（北京时间）查询到 phone_01 在线。机型为 Example Phone，Android API 级别为 36，已开机 2 小时 3 分 4 秒。

## 4. 遇到问题怎么处理

- **没有 JP 连接**　报告「当前 Agent 尚未接入 JP MCP」，不要把手机判断为离线。
- **401 或 403**　请管理员检查客户端授权及工作区。不要重试猜测凭据。
- **列表为空或找不到目标**　确认手机开关、最近心跳和工作区。在设备上线后新建会话，再列举一次。仍无工具时，报告「当前会话未发现目标」。
- **Unknown tool**　重新发现工具，检查是否复制了完整名称。不要手工截断前缀。
- **Device offline 或超时**　请用户确认手机网络和开关。只读状态查询可重试一次。重试失败时不要返回缓存状态。
- **用户要求点击、截图或输入**　明确说明当前 JP 设备服务只开放状态查询，未执行该操作。不要调用其他设备的同名工具。

[返回设备管理](https://device.qiaoidea.site/devices/) · [下载或读取 Markdown](https://device.qiaoidea.site/agent-guide.md)
