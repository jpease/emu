# SPIKE #253: what a Linux session sees of the network. Run by the session's tool, in its container (--network host).
echo "--- links"; ls /sys/class/net; for i in /sys/class/net/*; do echo "${i##*/} $(cat "$i/operstate")"; done
echo "--- routes"; cat /proc/net/route; cat /proc/net/ipv6_route
echo "--- addresses"; (ip -br addr || awk '/32 host/ {print f} {f=$2}' /proc/net/fib_trie | sort -u) 2>/dev/null
echo "--- direct"
for t in 1.1.1.1/443 192.168.64.1/22 192.168.64.1/53 10.0.0.1/80; do timeout 4 bash -c "exec 3<>/dev/tcp/$t" 2>&1 | tail -1; done
python3 - <<'PY'
import socket, os
print("--- vsock from the agent, uid", os.getuid())
for cid in (0, 1, 2, 3):
    for port in (22, 1024, 3128):
        s = socket.socket(socket.AF_VSOCK, socket.SOCK_STREAM); s.settimeout(3)
        try: s.connect((cid, port)); print(cid, port, "CONNECTED")
        except OSError as e: print(cid, port, e)
        s.close()
for port in (22, 23, 2222):
    s = socket.socket(socket.AF_VSOCK, socket.SOCK_STREAM)
    try: s.bind((socket.VMADDR_CID_ANY, port)); print("bind", port, "ok")
    except OSError as e: print("bind", port, e)
PY
