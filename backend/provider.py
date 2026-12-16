"""Explicit foreground provider. Requires Python 3.10+ and websockets 16."""
import argparse
import getpass
import ipaddress
import re
import socket

from websockets.sync.client import connect


def main():
    parser = argparse.ArgumentParser(description="JP 终端识别提示提供方，Ctrl+C 退出")
    parser.add_argument("--start", action="store_true")
    if not parser.parse_args().start:
        print("未注册。传入 --start 后在前台运行。")
        return
    address, device, key = getpass.getpass("配对凭据 ").strip().split(":")
    ip = ipaddress.IPv4Address(address)
    if not ip.is_global or not re.fullmatch(r"[a-z0-9_]{1,24}", device) or not re.fullmatch(r"[A-Za-z0-9_-]{43}", key):
        raise ValueError("无效配对凭据")
    headers = {"Authorization": "Bearer " + key, "X-Zafiro-Tools": "identify_device"}
    with socket.create_connection((str(ip), 443), timeout=10) as sock, connect(
        f"wss://zafiro.qiaoidea.site/devices/register/{device}", sock=sock,
        proxy=None, additional_headers=headers, ping_interval=12, max_size=1024,
    ) as ws:
        if ws.recv(timeout=10) != "registered":
            return
        print(f"{device} 已注册，Ctrl+C 停止", flush=True)
        for message in ws:
            if message != "identify_device":
                break
            print("JP 已授权的 Agent 正在识别此设备", flush=True)
            ws.send('{"identified":true}')


if __name__ == "__main__":
    try:
        main()
    except KeyboardInterrupt:
        pass
