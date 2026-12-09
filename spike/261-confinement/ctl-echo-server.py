#!/usr/bin/python3
"""Throwaway stand-in for emu's control process (#261 spike). Runs OUTSIDE the sandbox.

Listens on one Unix socket, answers each line with "emu-ctl-echo: <line> docker_containers=<n>", where n comes from
`docker ps -q` run here, outside the sandbox. Not product code.
"""
import os
import socket
import subprocess
import sys

path = sys.argv[1]
if os.path.exists(path):
    os.unlink(path)
srv = socket.socket(socket.AF_UNIX, socket.SOCK_STREAM)
srv.bind(path)
os.chmod(path, 0o600)
srv.listen(4)
print("listening", path, flush=True)
while True:
    conn, _ = srv.accept()
    with conn:
        data = conn.recv(4096).decode(errors="replace").strip()
        r = subprocess.run(["docker", "ps", "-q"], capture_output=True, text=True)
        n = len(r.stdout.split()) if r.returncode == 0 else f"error:{r.returncode}"
        conn.sendall(f"emu-ctl-echo: {data} docker_containers={n}\n".encode())
        print("served", repr(data), flush=True)
