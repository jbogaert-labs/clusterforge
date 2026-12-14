#!/usr/bin/env python3
"""Media-platform-node status voor Zabbix.

Draait als root via systemd-timer (media-zbx.timer, elke 30 s) en schrijft
/run/media-zbx/status.json. De Zabbix-agent leest dat bestand alleen
(UserParameter media.status), zodat de agent geen root, docker- of
journal-rechten nodig heeft. Alleen standaardbibliotheek, geen geheimen.

Instellingen (optioneel) in /etc/zabbix/media-zbx.conf (KEY=waarde).
"""
import json, os, re, socket, subprocess, sys, time, urllib.request

CONF = {
    "APP_VIP": "192.168.10.145",
    "DB_VIP": "192.168.10.144",
    "HEALTH_URL": "http://127.0.0.1/health/ready",
    "API_UNIT": "cf-seaweedfs",          # op alle nodes
    "PLATFORM_UNIT": "cf-platform",       # alleen op de VIP-node (compose-stack)
    "MOUNT_UNIT": "cf-platform-mount",   # weed mount (FUSE), MemoryMax 2G
    "MOUNT_PATH": "/srv/platform-data",
    "ETCD_UNIT": "etcd",
    "CLAMD_UNIT": "clamav-daemon",
    "CLAMD_ADDR": "172.17.0.1:3310",
    "QBIT_CONTAINER": "cf-platform-qbittorrent-1",
    "PLATFORM_CONTAINER": "cf-platform-platform-1",
    "GPU_CONTAINERS": "ondertitelaar,upscaler",   # naamdelen; alleen op de GPU-node
    "BACKUP_UNIT": "cf-platform-backup",
    "BACKUP_DIR": "/var/backups/cf-platform",
    "COMMIT_FILE": "/var/lib/clusterforge/platform-image.rev",  # platform-ctl.sh (rev van het image)
    "PATRONI_UNIT": "patroni",
    "PATRONI_CONFIG": "/etc/patroni/clusterforge.yml",
    "PATRONI_URL": "",          # leeg = afleiden uit restapi.listen in PATRONI_CONFIG
    "PG_PORT": "5432",
    "OUT": "/run/media-zbx/status.json",
}
CONF_FILE = os.environ.get("CF_ZBX_CONF") or "/etc/zabbix/media-zbx.conf"


def load_conf():
    try:
        with open(CONF_FILE) as f:
            for line in f:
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


def unit_state(unit):
    """0 = inactief, 1 = actief, 2 = failed, 3 = bezig (activating/deactivating/reloading), 4 = onbekend/ontbreekt."""
    rc, out = run(["systemctl", "show", unit, "-p", "ActiveState,Result,LoadState,NRestarts"])
    p = dict(l.split("=", 1) for l in out.splitlines() if "=" in l)
    st = p.get("ActiveState", "")
    code = {"inactive": 0, "active": 1, "failed": 2, "activating": 3,
            "deactivating": 3, "reloading": 3}.get(st, 4)
    if p.get("LoadState") == "not-found":
        code = 4
    return code, p.get("Result", ""), int(p.get("NRestarts", "0") or 0)


def has_ip(ip):
    # geen grep -q na een pipe (SIGPIPE-les van 1/12): volledig inlezen
    rc, out = run(["ip", "-o", "addr", "show"])
    return 1 if re.search(r"\sinet6?\s" + re.escape(ip) + r"/", out) else 0


def container_running(name):
    rc, out = run(["docker", "inspect", "-f", "{{.State.Running}}", name])
    return 1 if rc == 0 and out.strip() == "true" else 0


def http_json(url, timeout=5):
    t0 = time.time()
    try:
        req = urllib.request.Request(url, headers={"User-Agent": "media-zbx"})
        with urllib.request.urlopen(req, timeout=timeout) as r:
            body = r.read(65536).decode("utf-8", "replace")
            code = r.status
    except urllib.error.HTTPError as e:
        code, body = e.code, e.read(65536).decode("utf-8", "replace")
    except Exception:
        return 0, None, int((time.time() - t0) * 1000)
    ms = int((time.time() - t0) * 1000)
    try:
        return code, json.loads(body), ms
    except Exception:
        return code, None, ms


def patroni_base():
    if CONF["PATRONI_URL"]:
        return CONF["PATRONI_URL"].rstrip("/"), ""
    name, listen, https, in_rest = "", "127.0.0.1:8008", False, False
    try:
        with open(CONF["PATRONI_CONFIG"]) as f:
            for line in f:
                if re.match(r"^name:", line):
                    name = line.split(":", 1)[1].strip().strip("'\"")
                if re.match(r"^restapi:", line):
                    in_rest = True
                    continue
                if in_rest and re.match(r"^\S", line):
                    in_rest = False
                if in_rest:
                    m = re.match(r"^\s+listen:\s*['\"]?([^'\"\s]+)", line)
                    if m:
                        listen = m.group(1)
                    if re.match(r"^\s+certfile:", line):
                        https = True
    except Exception:
        pass
    host, _, port = listen.rpartition(":")
    if host in ("", "0.0.0.0", "*", "::", "[::]"):
        host = "127.0.0.1"
    return ("https" if https else "http") + "://" + host + ":" + port, name


def keepalived_states():
    """Laatste VRRP-toestand per instance uit de journal."""
    rc, out = run(["journalctl", "-u", "keepalived", "-o", "cat", "--no-pager", "-n", "2000"], timeout=10)
    states = {}
    for l in out.splitlines():
        m = re.search(r"\(([^)]+)\) Entering (MASTER|BACKUP|FAULT) STATE", l)
        if m:
            states[m.group(1)] = m.group(2)
        m = re.search(r"\(([^)]+)\) Entering FAULT", l)
        if m:
            states[m.group(1)] = "FAULT"
    return states


def oom_kills():
    total = 0
    for path in ("/sys/fs/cgroup/memory.events",):
        try:
            with open(path) as f:
                for l in f:
                    k, v = l.split()
                    if k == "oom_kill":
                        total += int(v)
        except Exception:
            pass
    return total


def main():
    load_conf()
    s = {"ts": int(time.time()), "collector": "1.0", "host": socket.gethostname()}

    s["vip_app"] = has_ip(CONF["APP_VIP"])
    s["vip_db"] = has_ip(CONF["DB_VIP"])

    ka, _, _ = unit_state("keepalived")
    s["keepalived_service"] = ka
    st = keepalived_states()
    s["keepalived_instances"] = st
    s["keepalived_fault"] = sum(1 for v in st.values() if v == "FAULT")
    s["keepalived_master"] = sum(1 for v in st.values() if v == "MASTER")

    s["api_service"], s["api_result"], s["api_restarts"] = unit_state(CONF["API_UNIT"])
    s["platform_service"], s["platform_result"], s["platform_restarts"] = unit_state(CONF["PLATFORM_UNIT"])

    code, body, ms = http_json(CONF["HEALTH_URL"])
    s["health_http"], s["health_ms"] = code, ms
    b = body if isinstance(body, dict) else {}
    chk = b.get("checks", {}) if isinstance(b.get("checks"), dict) else {}
    s["health_ok"] = 1 if code == 200 and str(b.get("status", "")).lower() == "ok" else 0
    s["health_db_ok"] = 1 if str(chk.get("database", "")).lower() == "ok" else 0
    s["health_data_ok"] = 1 if str(chk.get("data", "")).lower() == "ok" else 0
    s["health_failed_checks"] = ",".join(sorted(k for k, v in chk.items() if str(v).lower() != "ok"))
    s["version"] = str(b.get("version", ""))
    try:
        s["commit"] = open(CONF["COMMIT_FILE"]).read().strip()[:12]
    except Exception:
        s["commit"] = ""

    # back-up: draait alleen op de node met de DB-VIP; leeftijd nieuwste dump
    s["backup_service"], s["backup_result"], _ = unit_state(CONF["BACKUP_UNIT"])
    s["backup_failed"] = 1 if s["backup_result"] not in ("", "success") else 0
    newest, size = 0, 0
    import glob
    dirs = [d for d in CONF["BACKUP_DIR"].split(",") if d.strip()]
    for dr in dirs:
        # cf-<app>-ctl.sh backup: submap per back-up met database.dump; anders: losse dumpbestanden
        cands = glob.glob(os.path.join(dr.strip(), "*", "database.dump")) or \
            [os.path.join(dr.strip(), f) for f in (os.listdir(dr.strip()) if os.path.isdir(dr.strip()) else [])]
        for p in cands:
            try:
                st = os.stat(p)
            except Exception:
                continue
            if os.path.isfile(p) and st.st_mtime > newest:
                newest, size = st.st_mtime, st.st_size
    s["backup_age_s"] = int(time.time() - newest) if newest else 999999999
    s["backup_size"] = size


    # weed mount (FUSE): aanwezig, antwoordt binnen 5 s, geheugen van de unit
    s["mount_service"], _, s["mount_restarts"] = unit_state(CONF["MOUNT_UNIT"])
    s["mount_present"] = 1 if os.path.ismount(CONF["MOUNT_PATH"]) else 0
    rc, _ = run(["timeout", "5", "stat", "-t", CONF["MOUNT_PATH"] + "/."], timeout=8)
    s["mount_responsive"] = 1 if rc == 0 and s["mount_present"] else 0
    rc, out = run(["systemctl", "show", CONF["MOUNT_UNIT"], "-p", "MemoryCurrent,MemoryMax"])
    mm = dict(l.split("=", 1) for l in out.splitlines() if "=" in l)
    cur = int(mm["MemoryCurrent"]) if mm.get("MemoryCurrent", "").isdigit() else 0
    mx = int(mm["MemoryMax"]) if mm.get("MemoryMax", "").isdigit() else 0
    s["mount_mem"] = cur
    s["mount_mem_pct"] = round(100.0 * cur / mx, 1) if mx else 0.0

    s["etcd_service"], _, _ = unit_state(CONF["ETCD_UNIT"])
    s["clamd_service"], _, _ = unit_state(CONF["CLAMD_UNIT"])
    try:
        h, p = CONF["CLAMD_ADDR"].rsplit(":", 1)
        with socket.create_connection((h, int(p)), timeout=5) as c:
            c.sendall(b"zPING\0")
            s["clamd_ping"] = 1 if c.recv(16).startswith(b"PONG") else 0
    except Exception:
        s["clamd_ping"] = 0

    rc, out = run(["docker", "ps", "-a", "--format", "{{.Names}}\t{{.State}}"])
    cs = dict(l.split("\t", 1) for l in out.splitlines() if "\t" in l)
    s["qbit_running"] = 1 if cs.get(CONF["QBIT_CONTAINER"]) == "running" else 0
    s["platform_running"] = 1 if cs.get(CONF["PLATFORM_CONTAINER"]) == "running" else 0
    s["platform_containers_running"] = sum(1 for n, st in cs.items() if n.startswith("cf-platform-") and st == "running")
    gpu_names = [g.strip() for g in CONF["GPU_CONTAINERS"].split(",") if g.strip()]
    gc = {n: st for n, st in cs.items() if any(g in n for g in gpu_names)}
    s["gpu_helpers_total"] = len(gc)
    s["gpu_helpers_running"] = sum(1 for st in gc.values() if st == "running")

    rc, out = run(["nvidia-smi", "--query-gpu=temperature.gpu,utilization.gpu,memory.used,memory.total",
                   "--format=csv,noheader,nounits"], timeout=10)
    s["gpu_present"] = 1 if rc == 0 and out.strip() else (-1 if rc == 255 else 0)
    try:
        t, u, mu, mt = [x.strip() for x in out.splitlines()[0].split(",")]
        s["gpu_temp"], s["gpu_util"], s["gpu_mem_pct"] = float(t), float(u), round(100.0 * float(mu) / max(float(mt), 1), 1)
    except Exception:
        s["gpu_temp"] = s["gpu_util"] = s["gpu_mem_pct"] = 0.0

    # database via DB-VIP (zoals de API hem gebruikt)
    rc, _ = run(["pg_isready", "-q", "-h", CONF["DB_VIP"], "-p", CONF["PG_PORT"], "-t", "5"])
    s["db_vip_ready"] = 1 if rc == 0 else 0

    pu, pu_result, pu_restarts = unit_state(CONF["PATRONI_UNIT"])
    s["patroni_service"], s["patroni_result"], s["patroni_restarts"] = pu, pu_result, pu_restarts
    s["patroni_oom_result"] = 1 if pu_result == "oom-kill" else 0

    base, myname = patroni_base()
    pcode, me, _ = http_json(base + "/patroni")
    ccode, cl, _ = http_json(base + "/cluster")
    me = me if isinstance(me, dict) else {}
    s["patroni_api_ok"] = 1 if me else 0
    role = str(me.get("role", ""))
    s["patroni_role_text"] = role
    s["patroni_role"] = {"master": 1, "primary": 1, "leader": 1, "standby_leader": 2,
                         "replica": 0}.get(role, -1)
    s["patroni_state"] = str(me.get("state", ""))
    s["patroni_running"] = 1 if s["patroni_state"] == "running" else 0
    s["timeline"] = int(me.get("timeline", 0) or 0)
    repl_state = str(me.get("replication_state", ""))
    s["replication_state"] = repl_state
    s["replica_streaming"] = 1 if repl_state == "streaming" else 0
    myname = myname or (me.get("patroni", {}) or {}).get("name", "") or s["host"]

    members = (cl or {}).get("members", []) if isinstance(cl, dict) else []
    s["cluster_api_ok"] = 1 if members else 0
    s["cluster_members"] = len(members)
    leaders = [m for m in members if m.get("role") in ("leader", "master", "primary", "standby_leader")]
    s["cluster_leaders"] = len(leaders)
    s["leader_timeline"] = int(leaders[0].get("timeline", 0) or 0) if leaders else 0
    def streaming(m):  # Patroni >= 3.0 meldt 'streaming'; oudere: running + numerieke lag
        if m.get("state") == "streaming":
            return True
        return (m.get("role") == "replica" and m.get("state") == "running"
                and isinstance(m.get("lag"), (int, float)))
    s["cluster_streaming"] = sum(1 for m in members if streaming(m))
    if s["patroni_role"] == 0 and not repl_state:
        s["replica_streaming"] = 1 if any(m.get("name") == myname and streaming(m) for m in members) else 0
    lags = []
    s["own_lag_bytes"] = 0
    for m in members:
        lag = m.get("lag")
        if isinstance(lag, (int, float)):
            lags.append(int(lag))
        elif m.get("role") not in ("leader", "master", "primary", "standby_leader"):
            lags.append(-1)  # 'unknown' = repliceert niet
        if m.get("name") == myname:
            s["own_lag_bytes"] = int(lag) if isinstance(lag, (int, float)) else (-1 if s["patroni_role"] == 0 else 0)
    s["max_lag_bytes"] = max([l for l in lags if l >= 0], default=0)
    s["unknown_lag_members"] = sum(1 for l in lags if l < 0)
    if s["patroni_role"] == 0 and s["leader_timeline"]:
        s["timeline_diff"] = 1 if s["timeline"] != s["leader_timeline"] else 0
    else:
        s["timeline_diff"] = 0

    # 0 = aanvaardt, 1 = weigert (bv. "shutting down"), 2 = geen antwoord, 3 = geen poging
    rc, _ = run(["pg_isready", "-q", "-h", "127.0.0.1", "-p", CONF["PG_PORT"], "-t", "5"])
    if rc == 255:
        for p in ("/usr/lib/postgresql/17/bin/pg_isready",):
            if os.path.exists(p):
                rc, _ = run([p, "-q", "-h", "127.0.0.1", "-p", CONF["PG_PORT"], "-t", "5"])
    s["pg_isready"] = rc if rc in (0, 1, 2, 3) else 3
    # postmaster zonder Patroni-leiding (achtergebleven 'shutting down')
    rc, out = run(["ps", "-eo", "args"])
    procs = out.splitlines()
    s["pg_backends"] = sum(1 for l in procs if l.startswith("postgres:"))
    s["pg_only_checkpointer"] = 1 if (any("checkpointer" in l for l in procs)
                                      and not any("walwriter" in l or "walreceiver" in l for l in procs)
                                      and s["pg_isready"] != 0) else 0

    s["oom_kills"] = oom_kills()

    try:
        mi = dict((l.split(":")[0], int(l.split()[1])) for l in open("/proc/meminfo") if len(l.split()) >= 2)
        s["mem_available_pct"] = round(100.0 * mi.get("MemAvailable", 0) / max(mi.get("MemTotal", 1), 1), 1)
    except Exception:
        s["mem_available_pct"] = -1
    try:
        s["load5"] = float(open("/proc/loadavg").read().split()[1])
    except Exception:
        s["load5"] = -1

    out_path = CONF["OUT"]
    os.makedirs(os.path.dirname(out_path), mode=0o755, exist_ok=True)
    tmp = out_path + ".tmp"
    with open(tmp, "w") as f:
        json.dump(s, f, separators=(",", ":"))
    os.chmod(tmp, 0o644)
    os.replace(tmp, out_path)


if __name__ == "__main__":
    try:
        main()
    except Exception as e:  # nooit een half bestand achterlaten
        print("media-zbx: %s" % e, file=sys.stderr)
        sys.exit(1)
