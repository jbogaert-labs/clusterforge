#!/usr/bin/env python3
"""ClusterForge-node status voor Zabbix.

Draait als root via systemd-timer (clusterforge-zbx.timer, elke 30 s) en schrijft
/run/clusterforge-zbx/status.json. De Zabbix-agent leest dat bestand alleen
(UserParameter clusterforge.status), zodat de agent geen root, docker- of
journal-rechten nodig heeft. Alleen standaardbibliotheek, geen geheimen.

Instellingen (optioneel) in /etc/zabbix/clusterforge-zbx.conf (KEY=waarde), of
in het bestand uit CF_ZBX_CONF (ClusterForge zet dat zelf).

1.1 (7/12): etcd/quorum, standby klaar, alleen-lezen/NATS/metrics uit health,
postmaster zonder Patroni, pending_restart, reinits, PG-verbindingen, schijf,
VIP op twee nodes (arping -D), certificaat, Docker en VictoriaMetrics.

1.2 (20/12): no false alarms. A postmaster under PID 1 is normal (Patroni
starts it through a helper that exits); it only counts as orphaned when
Patroni reports a state other than running and is not the primary, as in
the agent (bug 8/12). A reply to arping -D from one of our own interfaces
or from the default gateway (proxy ARP) is not a split-brain; the MAC that
answered is written as vip_app_dup_mac / vip_db_dup_mac.
"""
import json, os, re, socket, ssl, subprocess, sys, time, urllib.request

CONF = {
    "APP_VIP": "192.168.113.154",
    "DB_VIP": "192.168.113.155",
    "HEALTH_URL": "http://127.0.0.1:8080/api/v1/health",
    "CF_UNIT": "cf-clusterforge",
    "CF_CONTAINERS": "cf-clusterforge-server,cf-clusterforge-scanner",
    "PATRONI_UNIT": "patroni",
    "PATRONI_CONFIG": "/etc/patroni/clusterforge.yml",
    "PATRONI_URL": "",          # leeg = afleiden uit restapi.listen in PATRONI_CONFIG
    "PG_PORT": "5432",
    "OUT": "/run/clusterforge-zbx/status.json",
    "ETCD_URL": "http://127.0.0.1:2379",
    "ETCD_UNIT": "etcd",
    "VM_UNIT": "cf-clusterforge-vm",
    "VM_URL": "http://127.0.0.1:8428/health",
    "CTL": "/usr/local/lib/clusterforge/clusterforge-ctl.sh",
    "PG_DATA": "/var/lib/postgresql",
    "PG_SOCKET": "/var/run/postgresql",
    "CERT_HOST": "",            # bv. clusterforge.jbogaert.be (alleen gemeten op de node met het app-VIP)
    "CERT_PORT": "443",
}
CONF_FILE = os.environ.get("CF_ZBX_CONF") or "/etc/zabbix/clusterforge-zbx.conf"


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
        req = urllib.request.Request(url, headers={"User-Agent": "clusterforge-zbx"})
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


def vip_iface(ip):
    rc, out = run(["ip", "-o", "addr", "show"])
    for l in out.splitlines():
        if re.search(r"\sinet\s" + re.escape(ip) + r"/", l):
            return l.split()[1].split("@")[0]
    return ""


def own_macs():
    """MAC addresses of this machine's interfaces, lower case."""
    out = set()
    try:
        for name in os.listdir("/sys/class/net"):
            try:
                with open("/sys/class/net/%s/address" % name) as f:
                    mac = f.read().strip().lower()
                if mac and mac != "00:00:00:00:00:00":
                    out.add(mac)
            except OSError:
                pass
    except OSError:
        pass
    return out


def gateway_macs():
    """MAC addresses of the default gateways (they may answer by proxy ARP)."""
    out = set()
    _, routes = run(["ip", "-4", "route", "show", "default"])
    for gw in re.findall(r"\bvia\s+(\S+)", routes):
        _, neigh = run(["ip", "neigh", "show", gw])
        out.update(m.lower() for m in re.findall(r"lladdr\s+([0-9a-fA-F:]{17})", neigh))
    return out


def vip_dup(ip, mine):
    """(1, mac) = another machine answers for the VIP we carry; (0, "") = nobody;
    (-1, "") = not measured."""
    if not mine or not ip:
        return -1, ""
    iface = vip_iface(ip)
    if not iface:
        return -1, ""
    # arping -D (duplicate address detection) prints every reply with its MAC.
    rc, out = run(["arping", "-D", "-c", "2", "-w", "3", "-I", iface, ip], timeout=6)
    if rc not in (0, 1):
        return -1, ""
    macs = {m.lower() for m in re.findall(r"\[([0-9a-fA-F:]{17})\]", out)}
    others = macs - own_macs() - gateway_macs()
    if not others:
        return 0, ""
    return 1, sorted(others)[0]


def etcd(s):
    st, _, _ = unit_state(CONF["ETCD_UNIT"])
    s["etcd_service"] = st
    code, h, _ = http_json(CONF["ETCD_URL"].rstrip("/") + "/health", timeout=3)
    s["etcd_healthy"] = 1 if isinstance(h, dict) and str(h.get("health")) == "true" else 0
    members, healthy, leader = [], 0, 0
    try:
        req = urllib.request.Request(CONF["ETCD_URL"].rstrip("/") + "/v3/cluster/member/list", data=b"{}",
                                     headers={"Content-Type": "application/json"})
        with urllib.request.urlopen(req, timeout=3) as r:
            members = json.loads(r.read(262144)).get("members", []) or []
        req = urllib.request.Request(CONF["ETCD_URL"].rstrip("/") + "/v3/maintenance/status", data=b"{}",
                                     headers={"Content-Type": "application/json"})
        with urllib.request.urlopen(req, timeout=3) as r:
            leader = 1 if str(json.loads(r.read(65536)).get("leader", "0")) not in ("", "0") else 0
    except Exception:
        pass
    for m in members:
        ok = False
        for u in m.get("clientURLs", []) or []:
            c, b, _ = http_json(u.rstrip("/") + "/health", timeout=2)
            if isinstance(b, dict) and str(b.get("health")) == "true":
                ok = True
                break
        healthy += 1 if ok else 0
    s["etcd_members"] = len(members)
    s["etcd_members_healthy"] = healthy
    s["etcd_has_leader"] = leader


def standby(s):
    if not os.path.exists(CONF["CTL"]):
        s["standby_ready"], s["standby_reason"] = -1, "clusterforge-ctl.sh ontbreekt"
        return
    rc, out = run([CONF["CTL"], "klaar"], timeout=15)
    f = dict(l.split("=", 1) for l in out.splitlines() if "=" in l)
    s["standby_ready"] = int(f["klaar"]) if f.get("klaar") in ("0", "1") else -1
    s["standby_reason"] = f.get("reden", "")[:250]


def pg_orphan(procs, state="", role=""):
    """1 = a postmaster that Patroni does not manage (6/12).

    Patroni starts PostgreSQL through a helper process that exits at once,
    so a healthy postmaster has PID 1 (or systemd) as parent. Only when
    Patroni answers with a state other than running and is not the primary
    does a postmaster outside Patroni count (same rule as the agent)."""
    if state in ("", "running") or role in ("primary", "master", "leader", "standby_leader"):
        return 0
    rc, out = run(["ps", "-eo", "pid=,ppid=,args="])
    pids = {}
    for l in out.splitlines():
        p = l.split(None, 2)
        if len(p) == 3:
            pids[p[0]] = (p[1], p[2])
    for pid, (ppid, args) in pids.items():
        if re.search(r"(^|/)postgres(\s|$)", args.split(" -")[0]) and " -D " in args:
            parent = pids.get(ppid, ("", ""))[1]
            if "patroni" not in parent:
                return 1
    return 0


def reinits():
    rc, out = run(["journalctl", "-u", CONF["PATRONI_UNIT"], "-o", "cat", "--no-pager", "--since", "-6h"], timeout=10)
    return sum(1 for l in out.splitlines() if re.search(r"reinitiali[sz]", l, re.I) and not re.search(r"fail|error", l, re.I))


def pg_conns(s):
    s["pg_connections"] = s["pg_connections_idle"] = s["pg_max_connections"] = -1
    s["pg_connections_pct"] = -1
    if s.get("pg_isready") != 0:
        return
    q = ("select count(*), count(*) filter (where state='idle'), current_setting('max_connections') "
         "from pg_stat_activity where backend_type='client backend'")
    rc, out = run(["runuser", "-u", "postgres", "--", "psql", "-h", CONF["PG_SOCKET"], "-p", CONF["PG_PORT"],
                   "-XAtqc", q, "postgres"], timeout=8)
    p = out.strip().split("|")
    if rc == 0 and len(p) == 3:
        c, idle, mx = int(p[0]), int(p[1]), int(p[2])
        s["pg_connections"], s["pg_connections_idle"], s["pg_max_connections"] = c, idle, mx
        s["pg_connections_pct"] = round(100.0 * c / max(mx, 1), 1)


def disk_pct(path):
    try:
        st = os.statvfs(path)
        used = (st.f_blocks - st.f_bfree) * st.f_frsize
        avail = st.f_bavail * st.f_frsize
        pct = round(100.0 * used / max(used + avail, 1), 1)
        ipct = round(100.0 * (st.f_files - st.f_ffree) / st.f_files, 1) if st.f_files else 0
        return pct, ipct
    except Exception:
        return -1, -1


def cert_days(mine):
    host = CONF["CERT_HOST"]
    if not host or not mine:
        return -1
    try:
        ctx = ssl.create_default_context()
        with socket.create_connection((host, int(CONF["CERT_PORT"])), timeout=5) as sock:
            with ctx.wrap_socket(sock, server_hostname=host) as tls:
                end = ssl.cert_time_to_seconds(tls.getpeercert()["notAfter"])
        return round((end - time.time()) / 86400.0, 1)
    except Exception:
        return -2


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
    s = {"ts": int(time.time()), "collector": "1.1", "host": socket.gethostname()}

    s["vip_app"] = has_ip(CONF["APP_VIP"])
    s["vip_db"] = has_ip(CONF["DB_VIP"])

    ka, _, _ = unit_state("keepalived")
    s["keepalived_service"] = ka
    st = keepalived_states()
    s["keepalived_instances"] = st
    s["keepalived_fault"] = sum(1 for v in st.values() if v == "FAULT")
    s["keepalived_master"] = sum(1 for v in st.values() if v == "MASTER")

    cf, cf_result, cf_restarts = unit_state(CONF["CF_UNIT"])
    s["cf_service"], s["cf_result"], s["cf_restarts"] = cf, cf_result, cf_restarts
    names = [n.strip() for n in CONF["CF_CONTAINERS"].split(",") if n.strip()]
    s["cf_containers_running"] = sum(container_running(n) for n in names)
    s["cf_containers_expected"] = len(names)

    code, body, ms = http_json(CONF["HEALTH_URL"])
    s["health_http"], s["health_ms"] = code, ms
    b = body if isinstance(body, dict) else {}
    s["health_status"] = str(b.get("status", ""))
    s["health_database"] = str(b.get("database", ""))
    s["version"] = str(b.get("version", ""))
    s["health_ok"] = 1 if code == 200 and s["health_status"].lower() in ("ok", "healthy", "up", "pass") else 0
    s["health_db_ok"] = 1 if s["health_database"].lower() in ("ok", "healthy", "up", "connected", "pass") else 0
    s["health_read_only"] = 1 if b.get("read_only") else 0
    tri = lambda v: 1 if v == "ok" else (0 if v == "unreachable" else -1)
    s["health_nats_ok"] = tri(str(b.get("nats", "")))
    s["health_metrics_ok"] = tri(str(b.get("metrics", "")))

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
    s["patroni_pending_restart"] = 1 if me.get("pending_restart") else 0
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

    s["pg_orphan"] = pg_orphan(procs, s.get("patroni_state", ""), s.get("patroni_role_text", ""))
    s["patroni_reinit_6h"] = reinits()
    pg_conns(s)

    s["oom_kills"] = oom_kills()

    etcd(s)
    standby(s)
    s["docker_service"], _, _ = unit_state("docker")
    s["vm_service"], _, _ = unit_state(CONF["VM_UNIT"])
    code, _, _ = http_json(CONF["VM_URL"], timeout=3)
    s["vm_http_ok"] = 1 if code == 200 else 0
    s["disk_root_pct"], s["disk_root_inode_pct"] = disk_pct("/")
    s["disk_pg_pct"], _ = disk_pct(CONF["PG_DATA"]) if os.path.isdir(CONF["PG_DATA"]) else (-1, -1)
    s["vip_app_dup"], s["vip_app_dup_mac"] = vip_dup(CONF["APP_VIP"], s["vip_app"])
    s["vip_db_dup"], s["vip_db_dup_mac"] = vip_dup(CONF["DB_VIP"], s["vip_db"])
    s["cert_days"] = cert_days(s["vip_app"])

    try:
        mi = dict((l.split(":")[0], int(l.split()[1])) for l in open("/proc/meminfo") if len(l.split()) >= 2)
        s["mem_available_pct"] = round(100.0 * mi.get("MemAvailable", 0) / max(mi.get("MemTotal", 1), 1), 1)
    except Exception:
        s["mem_available_pct"] = -1
    try:
        s["load5"] = float(open("/proc/loadavg").read().split()[1])
    except Exception:
        s["load5"] = -1
    rc, out = run(["ss", "-Hltn", "sport = :4222"])
    s["nats_listen"] = 1 if out.strip() else 0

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
        print("clusterforge-zbx: %s" % e, file=sys.stderr)
        sys.exit(1)
