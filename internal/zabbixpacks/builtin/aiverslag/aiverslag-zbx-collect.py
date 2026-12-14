#!/usr/bin/env python3
"""aiverslag-status (CT 151, LokaleAI-1) voor Zabbix.

Draait als root via aiverslag-zbx.timer (elke 30 s) en schrijft /run/aiverslag-zbx/status.json.
De Zabbix-agent leest alleen dat bestand (UserParameter aiverslag.status). Alleen standaardbibliotheek,
geen geheimen: /api/inzicht/ping is bewust zonder login en geeft alleen versie en guard-modus.
Instellingen (optioneel): /etc/zabbix/aiverslag-zbx.conf (KEY=waarde).
"""
import json, os, subprocess, sys, time, urllib.request

CONF = {
    "PING_URL": "http://127.0.0.1:8088/api/inzicht/ping",
    "OLLAMA_URL": "http://127.0.0.1:11434",
    "SERVICES": "aiverslag-web,aiverslag-meldwachter,ollama",
    # oneshot-taken met hun timer
    "JOBS": "aiverslag-run,aiverslag-inzicht,aiverslag-werker,aiverslag-github",
    "DATA_DIR": "/opt/aiverslag",
    "OUT": "/run/aiverslag-zbx/status.json",
}
CONF_FILE = os.environ.get("CF_ZBX_CONF") or "/etc/zabbix/aiverslag-zbx.conf"


def load_conf():
    try:
        for line in open(CONF_FILE):
            line = line.strip()
            if line and not line.startswith("#") and "=" in line:
                k, v = line.split("=", 1)
                CONF[k.strip()] = v.strip().strip('"')
    except FileNotFoundError:
        pass


def run(cmd, timeout=8):
    try:
        p = subprocess.run(cmd, capture_output=True, text=True, timeout=timeout)
        return p.returncode, p.stdout
    except Exception:
        return 255, ""


def show(unit, props):
    rc, out = run(["systemctl", "show", unit, "-p", ",".join(props)])
    return dict(l.split("=", 1) for l in out.splitlines() if "=" in l)


STATE = {"inactive": 0, "active": 1, "failed": 2, "activating": 3, "deactivating": 3, "reloading": 3}


def unit_code(p):
    if p.get("LoadState") == "not-found":
        return 4
    return STATE.get(p.get("ActiveState", ""), 4)


def usec_age(v):
    """systemd-tijd in µs (…Monotonic is lastig in LXC) → leeftijd in s; -1 = nooit."""
    try:
        v = int(v)
    except Exception:
        return -1
    return int(time.time() - v / 1e6) if v > 0 else -1


def http_json(url, timeout=5):
    t0 = time.time()
    try:
        with urllib.request.urlopen(urllib.request.Request(url, headers={"User-Agent": "aiverslag-zbx"}), timeout=timeout) as r:
            code, body = r.status, r.read(262144).decode("utf-8", "replace")
    except urllib.error.HTTPError as e:
        code, body = e.code, ""
    except Exception:
        return 0, None, int((time.time() - t0) * 1000)
    ms = int((time.time() - t0) * 1000)
    try:
        return code, json.loads(body), ms
    except Exception:
        return code, None, ms


def main():
    load_conf()
    s = {"ts": int(time.time()), "collector": "1.0"}

    svc = {}
    for u in [x.strip() for x in CONF["SERVICES"].split(",") if x.strip()]:
        p = show(u, ["ActiveState", "LoadState", "NRestarts"])
        svc[u] = {"state": unit_code(p), "restarts": int(p.get("NRestarts", "0") or 0)}
    s["services"] = svc

    jobs = {}
    for j in [x.strip() for x in CONF["JOBS"].split(",") if x.strip()]:
        p = show(j + ".service", ["ActiveState", "LoadState", "Result", "ExecMainExitTimestamp",
                                  "ExecMainStartTimestamp", "ExecMainStatus"])
        t = show(j + ".timer", ["ActiveState", "LoadState"])
        # systemctl show geeft tijden als tekst; de *Timestamp-waarden in µs halen we met --timestamp=unix
        rc, out = run(["systemctl", "show", j + ".service", "--timestamp=unix", "-p", "ExecMainExitTimestamp"])
        age = -1
        for l in out.splitlines():
            if l.startswith("ExecMainExitTimestamp=@"):
                try:
                    age = int(time.time() - int(l.split("@", 1)[1]))
                except Exception:
                    pass
        jobs[j] = {"timer": unit_code(t), "running": 1 if p.get("ActiveState") in ("activating", "active") else 0,
                   "failed": 0 if p.get("Result", "success") == "success" else 1,
                   "exit": int(p.get("ExecMainStatus", "0") or 0), "age": age}
    s["jobs"] = jobs

    code, body, ms = http_json(CONF["PING_URL"])
    b = body if isinstance(body, dict) else {}
    s["web_http"], s["web_ms"] = code, ms
    s["web_ok"] = 1 if code == 200 and b.get("ok") is True else 0
    s["version"] = str(b.get("versie", ""))
    s["guard"] = str(b.get("guard", ""))

    code, tags, _ = http_json(CONF["OLLAMA_URL"].rstrip("/") + "/api/tags")
    s["ollama_ok"] = 1 if code == 200 else 0
    s["ollama_models"] = len((tags or {}).get("models", [])) if isinstance(tags, dict) else 0
    code, ps, _ = http_json(CONF["OLLAMA_URL"].rstrip("/") + "/api/ps")
    s["ollama_loaded"] = len((ps or {}).get("models", [])) if isinstance(ps, dict) else 0

    # GPU (3060 Ti, gedeeld per klokminuut). rc != 0 = GPU weg (bv. Xid 79, 25/11)
    rc, out = run(["nvidia-smi", "--query-gpu=temperature.gpu,utilization.gpu,memory.used,memory.total,power.draw",
                   "--format=csv,noheader,nounits"], timeout=10)
    s["gpu_present"] = 1 if rc == 0 and out.strip() else (-1 if rc == 255 else 0)  # -1 = geen nvidia-smi
    try:
        t, u, mu, mt, pw = [x.strip() for x in out.splitlines()[0].split(",")]
        s["gpu_temp"], s["gpu_util"] = float(t), float(u)
        s["gpu_mem_pct"] = round(100.0 * float(mu) / max(float(mt), 1), 1)
        s["gpu_power"] = float(pw) if pw.replace(".", "", 1).isdigit() else 0.0
    except Exception:
        s["gpu_temp"] = s["gpu_util"] = s["gpu_mem_pct"] = s["gpu_power"] = 0.0

    try:
        st = os.statvfs(CONF["DATA_DIR"])
        s["data_free_pct"] = round(100.0 * st.f_bavail / max(st.f_blocks, 1), 1)
    except Exception:
        s["data_free_pct"] = -1
    try:
        mi = dict((l.split(":")[0], int(l.split()[1])) for l in open("/proc/meminfo") if len(l.split()) >= 2)
        s["mem_available_pct"] = round(100.0 * mi.get("MemAvailable", 0) / max(mi.get("MemTotal", 1), 1), 1)
    except Exception:
        s["mem_available_pct"] = -1
    try:
        for l in open("/sys/fs/cgroup/memory.events"):
            k, v = l.split()
            if k == "oom_kill":
                s["oom_kills"] = int(v)
    except Exception:
        pass
    s.setdefault("oom_kills", 0)

    os.makedirs(os.path.dirname(CONF["OUT"]), mode=0o755, exist_ok=True)
    tmp = CONF["OUT"] + ".tmp"
    with open(tmp, "w") as f:
        json.dump(s, f, separators=(",", ":"))
    os.chmod(tmp, 0o644)
    os.replace(tmp, CONF["OUT"])


if __name__ == "__main__":
    try:
        main()
    except Exception as e:
        print("aiverslag-zbx: %s" % e, file=sys.stderr)
        sys.exit(1)
