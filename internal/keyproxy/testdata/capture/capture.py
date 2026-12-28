#!/usr/bin/env python3
"""Run inside a --network none container: listen on 127.0.0.1:8080, run each CLI once and write each one's requests to
OUT/raw-NAME.json. Usage: capture.py OUT [BIN_DIR]; BIN_DIR holds the claude, codex and gemini to test."""
import json, os, subprocess, sys, threading, time
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

OUT = sys.argv[1]
BIN = sys.argv[2] if len(sys.argv) > 2 else ""   # dir holding the claude/codex/gemini bins to test
recorded = []
lock = threading.Lock()

class H(BaseHTTPRequestHandler):
    protocol_version = "HTTP/1.1"
    def log_message(self, *a): pass
    def _any(self):
        n = int(self.headers.get("Content-Length") or 0)
        body = self.rfile.read(n) if n else b""
        hdrs = [(k, v) for k, v in self.headers.items()]
        with lock:
            recorded.append({"method": self.command, "target": self.path, "headers": hdrs, "body": body.decode("utf-8", "replace")})
        up = {k.lower(): v for k, v in hdrs}
        if self.command == "GET" and up.get("upgrade", "").lower() == "websocket":
            self._send(403, b'{"error":"no websocket"}', "application/json"); return
        p = self.path.split("?")[0]
        if "/v1/messages" in p:
            out = json.dumps({"id": "msg_x", "type": "message", "role": "assistant", "model": "m", "content": [{"type": "text", "text": "hi"}], "stop_reason": "end_turn", "usage": {"input_tokens": 1, "output_tokens": 1}}).encode()
            self._send(200, out, "application/json")
        elif "/v1/responses" in p or "/backend-api/codex/responses" in p:
            ev = 'event: response.completed\ndata: {"type":"response.completed","response":{"id":"r","status":"completed","output":[],"usage":{"input_tokens":1,"output_tokens":1,"total_tokens":2}}}\n\n'
            self._send(200, ev.encode(), "text/event-stream")
        elif "streamGenerateContent" in p:
            self._send(200, ("data: " + json.dumps({"candidates": [{"content": {"role": "model", "parts": [{"text": "hi"}]}, "finishReason": "STOP"}], "usageMetadata": {"promptTokenCount": 1}}) + "\n\n").encode(), "text/event-stream")
        elif "generateContent" in p:
            self._send(200, json.dumps({"candidates": [{"content": {"role": "model", "parts": [{"text": '{"reasoning":"simple","model_choice":"flash"}'}]}, "finishReason": "STOP"}]}).encode(), "application/json")
        else:
            self._send(200, b"{}", "application/json")
    def _send(self, code, body, ctype):
        self.send_response(code); self.send_header("Content-Type", ctype); self.send_header("Content-Length", str(len(body))); self.end_headers(); self.wfile.write(body)
    do_GET = do_POST = do_PUT = do_DELETE = _any

srv = ThreadingHTTPServer(("127.0.0.1", 8080), H)
threading.Thread(target=srv.serve_forever, daemon=True).start()

os.makedirs("/work/repo", exist_ok=True)
subprocess.run(["git", "init", "-q", "/work/repo"], check=True)
base = dict(os.environ, EMU_SESSION="1", DISABLE_AUTOUPDATER="1", CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC="1")
if BIN:
    base["PATH"] = BIN + ":" + base["PATH"]
os.makedirs("/tmp/codex-login", exist_ok=True)
with open("/tmp/codex-login/auth.json", "w") as f:
    json.dump({"auth_mode": "apikey", "OPENAI_API_KEY": "emu-proxy-held"}, f)
runs = {
    "claude": (["claude", "-p", "hello"], {"CLAUDE_CODE_OAUTH_TOKEN": "emu-proxy-held", "ANTHROPIC_BASE_URL": "http://127.0.0.1:8080"}),
    "codex": (["codex", "-c", 'openai_base_url="http://127.0.0.1:8080/v1"', "-c", 'web_search="disabled"', "exec", "hello"], {"OPENAI_API_KEY": "emu-proxy-held"}),
    "codex-login": (["codex", "-c", 'openai_base_url="http://127.0.0.1:8080/backend-api/codex"', "-c", 'web_search="disabled"', "exec", "hello"], {"CODEX_HOME": "/tmp/codex-login"}),
    "gemini": (["gemini", "-p", "hello"], {"GEMINI_API_KEY": "emu-proxy-held", "GOOGLE_GEMINI_BASE_URL": "http://127.0.0.1:8080", "GEMINI_CLI_SYSTEM_SETTINGS_PATH": "/etc/emu-gemini-held-key.json", "GEMINI_CLI_TRUST_WORKSPACE": "true"}),
}
for name, (argv, env) in runs.items():
    with lock: recorded.clear()
    try:
        r = subprocess.run(argv, env=dict(base, **env), capture_output=True, text=True, stdin=subprocess.DEVNULL, timeout=90, cwd="/work/repo")
        rc = r.returncode; tail = (r.stdout + r.stderr)[-300:]
    except subprocess.TimeoutExpired:
        rc = "timeout"; tail = ""
    time.sleep(1)
    with lock: reqs = list(recorded)
    json.dump({"cli": name, "exit": rc, "tail": tail, "requests": reqs}, open(f"{OUT}/raw-{name}.json", "w"), indent=1)
    print(name, "exit", rc, "requests", len(reqs), [(q["method"], q["target"].split("?")[0]) for q in reqs][:12], flush=True)
