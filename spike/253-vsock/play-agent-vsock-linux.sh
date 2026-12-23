# What the Linux guest's agent, outside the session's container (whose seccomp profile refuses the socket), and root reach.
cat > "$S/logs/v.py" <<'PY'
import socket, os, threading
print("uid", os.getuid(), "local cid", socket.socket(socket.AF_VSOCK, socket.SOCK_STREAM) and open("/proc/sys/kernel/osrelease").read().strip())
def c(cid, port):
    s = socket.socket(socket.AF_VSOCK, socket.SOCK_STREAM); s.settimeout(4)
    try: s.connect((cid, port)); print("connect", cid, port, "CONNECTED", s.recv(20))
    except OSError as e: print("connect", cid, port, e)
for cid in (0, 1, 2, 3, 4):
    for port in (22, 1024): c(cid, port)
for port in (22, 23, 2222):
    s = socket.socket(socket.AF_VSOCK, socket.SOCK_STREAM)
    try: s.bind((socket.VMADDR_CID_ANY, port)); s.listen(); print("listen", port, "ok")
    except OSError as e: print("listen", port, e)
    if port == 2222: threading.Thread(target=lambda: s.accept()[0].send(b"mine"), daemon=True).start(); c(1, 2222); c(3, 2222)
PY
agent python3 - <"$S/logs/v.py"; admin sudo python3 - <"$S/logs/v.py"; admin 'uptime; sudo dmesg | tail -3; ip -br addr; ls /sys/class/net'
