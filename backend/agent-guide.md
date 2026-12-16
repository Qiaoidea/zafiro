# Agent 调用设备 MCP

先向管理员确认目标 ID 和设备已声明的工具。无需管理员密码或配对凭据。以下命令使用 Bash、curl 和 jq，请关闭命令跟踪，避免将密钥写入日志。

## 1. 提交最小权限申请

```bash
base=https://device.qiaoidea.site
request=$(curl -fsS "$base/access" -H 'Content-Type: application/json' \
  -d '{"agent":"codex","device":"pixel9","purpose":"检查设备是否在线","tools":["device_status"]}')
id=$(jq -er .id <<<"$request")
receipt=$(jq -er .receipt <<<"$request")
echo "$id"
```

向管理员提供申请编号，在[管理页](https://device.qiaoidea.site/devices/#agents)核对后批准。只分享编号，保留当前终端。申请 24 小时后过期。若需让设备显示固定提示，申请时在 tools 中加入 identify_device。终端示例仅支持该工具。

## 2. 领取令牌

```bash
grant=$(curl -fsS -X POST "$base/access/$id/claim" -H "Authorization: Bearer $receipt")
jq '{state,url,tools,expires}' <<<"$grant"
```

202 表示待审批，稍后重试。403 表示拒绝、过期或撤销。200 只返回一次令牌，请立即保存到 Agent 密钥存储。令牌从批准起有效 24 小时，绑定本次配对和所选工具。将返回的 url 配置为 MCP Streamable HTTP 地址，使用 Bearer 鉴权。

## 3. 验证调用

```bash
url=$(jq -er .url <<<"$grant")
token=$(jq -er .token <<<"$grant")
rpc() {
  curl -fsS "$url" -H "Authorization: Bearer $token" -H 'Content-Type: application/json' \
    -H 'Accept: application/json, text/event-stream' -d "$1"
}
rpc '{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"codex","version":"1"}}}'
rpc '{"jsonrpc":"2.0","method":"notifications/initialized"}'
rpc '{"jsonrpc":"2.0","id":2,"method":"tools/list"}'
rpc '{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"device_status","arguments":{}}}'
```

只调用列表中的工具。device_status 返回型号、Android SDK 和开机毫秒数。identify_device 无参数，返回 identified 表示设备已处理提示请求。检查响应中的 error。401 请检查令牌和目标设备，503 请让设备端检查开关。设备离线后有效授权可在原配对重连时恢复，解绑后必须重新申请。

[设备注册指南](https://device.qiaoidea.site/quickstart)
