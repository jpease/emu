#!/usr/bin/python3
"""Throwaway MCP stdio server for the #261 spike. Not product code.

Started by the host tool, so it runs wherever the tool runs (inside the sandbox when the tool is). Two tools:
  docker_ps  - tries Docker directly from this process (the "in-process MCP server" shape);
  ctl_echo   - forwards text to the control process over one Unix socket (the "thin MCP front" shape).
"""
import json
import socket
import subprocess
import sys

SOCK = sys.argv[1]
TOOLS = [
    {"name": "docker_ps", "description": "Run `docker ps -q` from this MCP server process.",
     "inputSchema": {"type": "object", "properties": {}}},
    {"name": "ctl_echo", "description": "Send text to the emu control process over its Unix socket.",
     "inputSchema": {"type": "object", "properties": {"text": {"type": "string"}}, "required": ["text"]}},
]


def call(name, args):
    if name == "docker_ps":
        try:
            r = subprocess.run(["docker", "ps", "-q"], capture_output=True, text=True, timeout=10)
            if r.returncode == 0:
                return f"docker ps OK: {len(r.stdout.split())} running containers"
            return f"docker ps FAILED (exit {r.returncode}): {r.stderr.strip()[-200:]}"
        except Exception as e:  # noqa: BLE001 - spike: report anything
            return f"docker ps FAILED: {e}"
    if name == "ctl_echo":
        try:
            c = socket.socket(socket.AF_UNIX, socket.SOCK_STREAM)
            c.settimeout(5)
            c.connect(SOCK)
            c.sendall((args.get("text", "") + "\n").encode())
            return "ctl socket OK: " + c.recv(4096).decode().strip()
        except Exception as e:  # noqa: BLE001
            return f"ctl socket FAILED: {e}"
    return f"unknown tool {name}"



# Self-test at start, written where the sandbox allows, so the result does not depend on the model calling a tool.
if len(sys.argv) > 2:
    with open(sys.argv[2], "a") as f:
        f.write(json.dumps({"docker_ps": call("docker_ps", {}), "ctl_echo": call("ctl_echo", {"text": "startup"})}) + "\n")
for line in sys.stdin:
    try:
        msg = json.loads(line)
    except ValueError:
        continue
    if "id" not in msg:
        continue
    m, mid = msg.get("method"), msg["id"]
    if m == "initialize":
        res = {"protocolVersion": msg.get("params", {}).get("protocolVersion", "2025-06-18"),
               "capabilities": {"tools": {}}, "serverInfo": {"name": "emu261-front", "version": "0"}}
    elif m == "tools/list":
        res = {"tools": TOOLS}
    elif m == "tools/call":
        p = msg.get("params", {})
        res = {"content": [{"type": "text", "text": call(p.get("name"), p.get("arguments") or {})}]}
    elif m == "ping":
        res = {}
    else:
        sys.stdout.write(json.dumps({"jsonrpc": "2.0", "id": mid,
                                     "error": {"code": -32601, "message": "method not found"}}) + "\n")
        sys.stdout.flush()
        continue
    sys.stdout.write(json.dumps({"jsonrpc": "2.0", "id": mid, "result": res}) + "\n")
    sys.stdout.flush()
