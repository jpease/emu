#!/usr/bin/env python3
"""Usage: trim.py RAW.json PROVIDER AUTH|- [first|last]. Turns the first or last non-GET request of a raw capture into a
fixture on stdout, trimmed as internal/keyproxy/testdata/README.md describes."""
import json, re, sys

raw_path, provider, auth = sys.argv[1], sys.argv[2], sys.argv[3]
which = sys.argv[4] if len(sys.argv) > 4 else "last"
raw = json.load(open(raw_path))
reqs = [r for r in raw["requests"] if r["method"] != "GET"]
req = reqs[0] if which == "first" else reqs[-1]
DROP = {"host", "connection", "content-length"}
UUID = re.compile(r"[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-([0-9a-fA-F])[0-9a-fA-F]{3}-([0-9a-fA-F])[0-9a-fA-F]{3}-[0-9a-fA-F]{12}")
ids = {}
def uuid_sub(m):
    k = m.group(0).lower()
    if k not in ids:
        ids[k] = "00000000-0000-%s000-%s000-%012d" % (m.group(1), m.group(2), len(ids) + 1)
    return ids[k]
def clean(s):
    s = UUID.sub(uuid_sub, s)
    return re.sub(r"[0-9a-f]{64}", "0" * 64, s)
def cut(v):
    if isinstance(v, str):
        v = clean(v)
        return v if len(v) <= 100 else v[:99].rstrip() + "\u2026"
    if isinstance(v, list): return [cut(x) for x in v]
    if isinstance(v, dict): return {k: cut(x) for k, x in v.items()}
    return v
def cut_schemas(v, in_schema=False):
    if isinstance(v, list): return [cut_schemas(x, in_schema) for x in v]
    if isinstance(v, dict):
        out = {}
        for k, x in v.items():
            if k in ("input_schema", "parameters", "parametersJsonSchema", "inputSchema"):
                out[k] = cut_schemas(x, True)
            elif in_schema and k == "properties" and isinstance(x, dict):
                kept = list(x.items())[:3]
                out[k] = {pk: cut_schemas(pv, True) for pk, pv in kept}
                if isinstance(v.get("required"), list):
                    out["required"] = [r for r in v["required"] if r in out[k]]
            elif k == "required" and "required" in out:
                continue
            else:
                out[k] = cut_schemas(x, in_schema)
        return out
    return v
headers = {}
for k, v in req["headers"]:
    if k.lower() in DROP: continue
    if k.lower() == "x-codex-turn-metadata":
        try: v = json.dumps(cut(json.loads(clean(v))), separators=(",", ":"))
        except ValueError: v = clean(v)
    else:
        v = clean(v)
    headers[k] = v
body = json.loads(req["body"])
body = cut_schemas(cut(body))
fx = {"provider": provider}
if auth != "-": fx["auth"] = auth
fx.update({"method": req["method"], "target": req["target"], "headers": headers, "body": body})
print(json.dumps(fx, indent=2, ensure_ascii=False))
