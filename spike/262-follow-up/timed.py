#!/usr/bin/env python3
"""Run a command without a terminal; record time to first stdout byte, total time and exit status.

usage: timed.py LABEL TIMEOUT_SECONDS [--stdin-file FILE] -- CMD...

Writes LABEL.out / LABEL.err beside the transcripts directory given by $T262_OUT (default ./transcripts)
and prints one line: label, first-byte seconds, first-stderr seconds, total seconds, exit status.
No secrets are written: the commands in this spike carry none.
"""
import os
import subprocess
import sys
import threading
import time

label, tmo = sys.argv[1], float(sys.argv[2])
args = sys.argv[3:]
stdin = subprocess.DEVNULL
if args and args[0] == "--stdin-file":
    stdin = open(args[1], "rb")
    args = args[2:]
assert args[0] == "--"
cmd = args[1:]
out_dir = os.environ.get("T262_OUT", "transcripts")
os.makedirs(out_dir, exist_ok=True)
t0 = time.monotonic()
p = subprocess.Popen(cmd, stdin=stdin, stdout=subprocess.PIPE, stderr=subprocess.PIPE)
first = {"out": None, "err": None}
bufs = {"out": bytearray(), "err": bytearray()}


def pump(name, f):
    while True:
        b = os.read(f.fileno(), 65536)
        if not b:
            return
        if first[name] is None:
            first[name] = time.monotonic() - t0
        bufs[name] += b


ths = [threading.Thread(target=pump, args=(n, f)) for n, f in (("out", p.stdout), ("err", p.stderr))]
for t in ths:
    t.start()
try:
    rc = p.wait(timeout=tmo)
except subprocess.TimeoutExpired:
    p.kill()
    rc = "wallclock-timeout"
for t in ths:
    t.join(5)
total = time.monotonic() - t0
open(f"{out_dir}/{label}.out", "wb").write(bufs["out"])
open(f"{out_dir}/{label}.err", "wb").write(bufs["err"])
f = lambda x: "-" if x is None else f"{x:.1f}s"
print(f"{label}: first-stdout={f(first['out'])} first-stderr={f(first['err'])} total={total:.1f}s exit={rc}")
