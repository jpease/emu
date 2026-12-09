#!/usr/bin/env python3
"""Drive a command through a pipe on stdin (no terminal), sending turns as the tool signals it is waiting.

usage: stream.py LABEL WALLCLOCK_SECONDS SPEC.json -- CMD...

SPEC.json is a list of steps, run in order:
  {"wait": "REGEX", "within": SECONDS, "capture": "NAME"}
                                           wait until REGEX matches stdout+stderr seen since the last step (fail on
                                           timeout); with "capture", group 1 of the match is kept as NAME
  {"sleep": SECONDS}                       wait
  {"send": "TEXT"}                         write TEXT to the tool's stdin (include the newline); %{NAME}% is replaced
                                           by a captured value
  {"close": true}                          close stdin (EOF)
  {"hold": SECONDS}                        keep stdin open and send nothing, watching output
Every stdout/stderr chunk is logged with its time since start to transcripts/LABEL.log; the raw streams go
to LABEL.out and LABEL.err. The last line printed is the exit status (or "killed by wall clock").
"""
import json
import os
import re
import subprocess
import sys
import threading
import time

label, wall, specf = sys.argv[1], float(sys.argv[2]), sys.argv[3]
assert sys.argv[4] == "--"
cmd = sys.argv[5:]
spec = json.load(open(specf))
out_dir = os.environ.get("T262_OUT", "transcripts")
os.makedirs(out_dir, exist_ok=True)
t0 = time.monotonic()
p = subprocess.Popen(cmd, stdin=subprocess.PIPE, stdout=subprocess.PIPE, stderr=subprocess.PIPE)
lock = threading.Lock()
since = bytearray()  # output since the last step
raw = {"out": bytearray(), "err": bytearray()}
log = open(f"{out_dir}/{label}.log", "w")


def now():
    return time.monotonic() - t0


def note(msg):
    with lock:
        log.write(f"[{now():7.2f}] {msg}\n")
        log.flush()


def pump(name, f):
    while True:
        b = os.read(f.fileno(), 65536)
        if not b:
            note(f"{name} EOF")
            return
        with lock:
            raw[name] += b
            since.extend(b)
        note(f"{name}: {b.decode(errors='replace').rstrip()[:600]!r}")


ths = [threading.Thread(target=pump, args=(n, f), daemon=True) for n, f in (("out", p.stdout), ("err", p.stderr))]
for t in ths:
    t.start()


def killed():
    return now() > wall


captured = {}
ok = True
for step in spec:
    if killed():
        ok = False
        break
    if "wait" in step:
        rx = re.compile(step["wait"].encode(), re.S)
        end = time.monotonic() + step.get("within", 60)
        while True:
            with lock:
                m = rx.search(bytes(since))
            if m:
                if "capture" in step:
                    captured[step["capture"]] = m.group(1).decode()
                with lock:
                    since.clear()
                note(f"step wait {step['wait']!r} matched")
                break
            if p.poll() is not None or time.monotonic() > end or killed():
                note(f"step wait {step['wait']!r} FAILED (exit={p.poll()})")
                ok = False
                break
            time.sleep(0.05)
        if not ok:
            break
    elif "sleep" in step:
        time.sleep(step["sleep"])
    elif "send" in step:
        text = step["send"]
        for k, v in captured.items():
            text = text.replace("%{" + k + "}%", v)
        try:
            p.stdin.write(text.encode())
            p.stdin.flush()
            note(f"SENT {len(text)} bytes")
        except BrokenPipeError:
            note("send: broken pipe (tool gone)")
            ok = False
            break
    elif "close" in step:
        p.stdin.close()
        note("stdin closed")
    elif "hold" in step:
        end = time.monotonic() + step["hold"]
        while time.monotonic() < end and p.poll() is None and not killed():
            time.sleep(0.1)
        note(f"hold ended (exit={p.poll()})")

try:
    rc = p.wait(timeout=max(1, wall - now()))
    status = f"exit={rc}"
except subprocess.TimeoutExpired:
    p.kill()
    status = "killed by wall clock"
for t in ths:
    t.join(5)
open(f"{out_dir}/{label}.out", "wb").write(raw["out"])
open(f"{out_dir}/{label}.err", "wb").write(raw["err"])
note(f"END {status}")
print(f"{label}: {status} steps_ok={ok} total={now():.1f}s")
