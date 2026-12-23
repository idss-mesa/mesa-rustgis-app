#!/bin/sh
# mesa-metrics.sh: the MESA analysis-monitor beacon (contract v1).
#
# Every MESA_METRICS_INTERVAL seconds it prints ONE line to the container log:
#
#   MESA_METRICS v1 {"t":1795981562,"cpu_us":123456,...}
#
# The MESA Portal reads the analysis container's log through the CyVerse
# Terrain API, takes these lines out of the Logs view and draws CPU, RAM,
# network, disk and GPU charts in the browser (Analyses → Monitor → Usage).
# Nothing listens on a port. The script only reads cgroup and /proc files and
# never stops the app: every failure is ignored and leaves a field null.
#
# Fields (integers; null when unknown). Counters only grow (they reset when the
# container restarts); the portal turns them into rates.
#   t           sample time, seconds since the epoch
#   cpu_us      CPU time used by the container, microseconds (counter)
#   cpu_quota   CPU limit in cores x 1000 (millicores), null = no limit
#   thr_us      time throttled by the CPU limit, microseconds (counter)
#   mem         memory in use, bytes (page cache included)
#   mem_ws      working set, bytes (mem minus inactive file cache, as kubectl top)
#   mem_max     memory limit, bytes, null = no limit
#   oom         OOM kills inside the container (counter)
#   io_r io_w   block-device bytes read / written (counter)
#   net_rx net_tx  network bytes received / sent, all interfaces but lo (counter)
#   pids        processes and threads in the container
#   gpus        [{"util": percent, "mem": bytes, "mem_total": bytes}, ...] or []
#
# Environment:
#   MESA_METRICS_INTERVAL  seconds between samples (default 10, minimum 2)
#   MESA_METRICS_OUT       file to append lines to instead of stdout, e.g.
#                          /proc/1/fd/1 when a supervisor captures our stdout
#   MESA_METRICS_DISABLE   set to 1 to exit at once
#   MESA_METRICS_ROOT      prefix for /sys/fs/cgroup and /proc (tests)
#   MESA_METRICS_NVIDIA_SMI  nvidia-smi command (default: nvidia-smi; empty = no GPU query)
#
# Usage: mesa-metrics.sh [--once]
#   Start it in the background from the image entrypoint, before the app's exec:
#     /usr/local/bin/mesa-metrics.sh &
#
# POSIX sh + awk only (dash, bash, busybox ash). Source: idss-mesa/mesa-portal
# deploy/vice/mesa-metrics.sh. Contract: docs/ANALYSIS_MONITOR.md.

[ "${MESA_METRICS_DISABLE:-0}" = "1" ] && exit 0

ROOT="${MESA_METRICS_ROOT:-}"
CG="$ROOT/sys/fs/cgroup"
PROC="$ROOT/proc"
SMI="${MESA_METRICS_NVIDIA_SMI-nvidia-smi}"
INTERVAL="${MESA_METRICS_INTERVAL:-10}"
case "$INTERVAL" in ''|*[!0-9]*) INTERVAL=10 ;; esac
[ "$INTERVAL" -lt 2 ] && INTERVAL=2

# One beacon per container: a second copy started by mistake exits quietly.
if [ "${1:-}" != "--once" ]; then
    LOCK="${TMPDIR:-/tmp}/.mesa-metrics.lock"
    if ! mkdir "$LOCK" 2>/dev/null; then
        OLD=$(cat "$LOCK/pid" 2>/dev/null)
        # Still ours only if that process is a beacon: a /tmp that outlived a container
        # restart can hold a pid now used by the app.
        if [ -n "$OLD" ] && kill -0 "$OLD" 2>/dev/null &&
            grep -q mesa-metrics "/proc/$OLD/cmdline" 2>/dev/null; then
            exit 0
        fi
        rm -rf "$LOCK" 2>/dev/null
        mkdir "$LOCK" 2>/dev/null || exit 0
    fi
    echo $$ > "$LOCK/pid" 2>/dev/null
    trap 'rm -rf "$LOCK" 2>/dev/null; exit 0' INT TERM HUP
fi

# --- cgroup layout -----------------------------------------------------------

V2=""
if [ -f "$CG/cgroup.controllers" ]; then
    V2="$CG"
    # Host cgroup namespace (old runtimes): our cgroup is a subdirectory.
    SUB=$(awk -F: '$1 == "0" { print $3; exit }' "$PROC/self/cgroup" 2>/dev/null)
    if [ -n "$SUB" ] && [ "$SUB" != "/" ] && [ -f "$CG$SUB/memory.current" ]; then
        V2="$CG$SUB"
    fi
fi

v1dir() {  # first existing v1 controller directory among the names given
    for name in "$@"; do
        if [ -d "$CG/$name" ]; then echo "$CG/$name"; return; fi
    done
}
if [ -z "$V2" ]; then
    CPUACCT=$(v1dir cpuacct "cpu,cpuacct" "cpuacct,cpu")
    CPU=$(v1dir cpu "cpu,cpuacct" "cpuacct,cpu")
    MEMORY=$(v1dir memory)
    BLKIO=$(v1dir blkio)
    PIDS=$(v1dir pids)
fi

# --- one sample ----------------------------------------------------------------
# Readable files are passed to ONE awk run (plus date, and nvidia-smi on GPU
# images): about three processes per sample.

FILES=""
add() { [ -r "$2" ] && FILES="$FILES $1=$2"; }
if [ -n "$V2" ]; then
    add cpustat "$V2/cpu.stat"; add cpumax "$V2/cpu.max"
    add memcur "$V2/memory.current"; add memmax "$V2/memory.max"
    add memstat "$V2/memory.stat"; add memev "$V2/memory.events"
    add iostat "$V2/io.stat"; add pids "$V2/pids.current"
else
    add cpuacct "$CPUACCT/cpuacct.usage"; add cpustat1 "$CPU/cpu.stat"
    add quota "$CPU/cpu.cfs_quota_us"; add period "$CPU/cpu.cfs_period_us"
    add memcur "$MEMORY/memory.usage_in_bytes"; add memmax1 "$MEMORY/memory.limit_in_bytes"
    add memstat1 "$MEMORY/memory.stat"; add oomctl "$MEMORY/memory.oom_control"
    if [ -s "$BLKIO/blkio.throttle.io_service_bytes" ]; then
        add blkio "$BLKIO/blkio.throttle.io_service_bytes"
    else
        add blkio "$BLKIO/blkio.io_service_bytes_recursive"
    fi
    add pids "$PIDS/pids.current"
fi
add netdev "$PROC/net/dev"
# An empty io.stat (no block I/O yet) means 0, not unknown.
HASIO=0
case "$FILES" in *iostat=*|*blkio=*) HASIO=1 ;; esac

# Each file is preceded by an awk assignment operand (src=<name>) that tags its lines.
ARGS=""
for f in $FILES; do ARGS="$ARGS src=${f%%=*} ${f#*=}"; done

SAMPLE_AWK='
function n(v) { return (v ~ /^[0-9]+$/) ? v : "null" }
function big(v) { return sprintf("%.0f", v) }
src == "cpustat"  && $1 == "usage_usec"     { cpu = $2 }
src == "cpustat"  && $1 == "throttled_usec" { thr = $2 }
src == "cpumax"   && $1 != "max" && $2 > 0  { quota = int($1 * 1000 / $2) }
src == "memcur"   { mem = $1 }
src == "memmax"   { mmax = $1 }
src == "memstat"  && $1 == "inactive_file"  { inact = $2 }
src == "memev"    && $1 == "oom_kill"       { oom = $2 }
src == "iostat"   { for (i = 2; i <= NF; i++) { split($i, kv, "="); if (kv[1] == "rbytes") r += kv[2]; if (kv[1] == "wbytes") w += kv[2] } io = 1 }
src == "cpuacct"  { cpu = big($1 / 1000) }
src == "cpustat1" && $1 == "throttled_time" { thr = big($2 / 1000) }
src == "quota"    { q = $1 }
src == "period"   { p = $1 }
src == "memmax1"  { if (length($1) < 18) mmax = $1 }
src == "memstat1" && $1 == "total_inactive_file" { inact = $2 }
src == "oomctl"   && $1 == "oom_kill"       { oom = $2 }
src == "blkio"    && NF == 3 { if ($2 == "Read") r += $3; if ($2 == "Write") w += $3; io = 1 }
src == "pids"     { pids = $1 }
src == "netdev"   && FNR > 2 {
    line = $0; sub(/^[ \t]+/, "", line); split(line, a, ":")
    if (a[1] != "lo" && split(a[2], f, " ") >= 9) { rx += f[1]; tx += f[9] }
    net = 1
}
END {
    if (hasio) io = 1
    if (q ~ /^[0-9]+$/ && p > 0) quota = int(q * 1000 / p)
    ws = ""
    if (mem ~ /^[0-9]+$/) { ws = (inact ~ /^[0-9]+$/) ? mem - inact : mem; if (ws < 0) ws = 0; ws = big(ws) }
    printf "\"cpu_us\":%s,\"cpu_quota\":%s,\"thr_us\":%s,\"mem\":%s,\"mem_ws\":%s,\"mem_max\":%s,\"oom\":%s,", \
        n(cpu), n(quota), n(thr), n(mem), n(ws), n(mmax), n(oom)
    printf "\"io_r\":%s,\"io_w\":%s,\"net_rx\":%s,\"net_tx\":%s,\"pids\":%s", \
        io ? big(r) : "null", io ? big(w) : "null", net ? big(rx) : "null", net ? big(tx) : "null", n(pids)
}'

GPU_AWK='
NF >= 3 && $1 ~ /^[0-9]+$/ && $2 ~ /^[0-9]+$/ && $3 ~ /^[0-9]+$/ && k < 16 {
    printf "%s{\"util\":%d,\"mem\":%.0f,\"mem_total\":%.0f}", (k++ ? "," : ""), $1, $2 * 1048576, $3 * 1048576
}'

HAVE_SMI=""
[ -n "$SMI" ] && command -v "$SMI" >/dev/null 2>&1 && HAVE_SMI=1
# A hung GPU driver must not stall sampling
TIMEOUT=""
command -v timeout >/dev/null 2>&1 && TIMEOUT="timeout 5"

sample() {
    T=$(date +%s)
    case "$T" in ''|*[!0-9]*) T=null ;; esac
    # shellcheck disable=SC2086  # ARGS is a list of awk operands without spaces
    BODY=$(awk -v hasio="$HASIO" "$SAMPLE_AWK" $ARGS </dev/null 2>/dev/null)
    [ -n "$BODY" ] || BODY='"cpu_us":null,"cpu_quota":null,"thr_us":null,"mem":null,"mem_ws":null,"mem_max":null,"oom":null,"io_r":null,"io_w":null,"net_rx":null,"net_tx":null,"pids":null'
    GPUS=""
    if [ -n "$HAVE_SMI" ]; then
        GPUS=$($TIMEOUT "$SMI" --query-gpu=utilization.gpu,memory.used,memory.total --format=csv,noheader,nounits 2>/dev/null | awk -F', *' "$GPU_AWK")
    fi
    printf 'MESA_METRICS v1 {"t":%s,%s,"gpus":[%s]}\n' "$T" "$BODY" "$GPUS"
}

emit() {
    if [ -n "${MESA_METRICS_OUT:-}" ]; then
        sample >> "$MESA_METRICS_OUT" 2>/dev/null
    else
        sample 2>/dev/null
    fi
}

if [ "${1:-}" = "--once" ]; then
    emit
    exit 0
fi

# Low priority: the beacon must never compete with the app.
renice -n 19 $$ >/dev/null 2>&1
# A failed fork (pids or memory limit reached) skips a sample instead of ending the beacon,
# since that is when the numbers matter most; only many failures in a row end it.
FAILS=0
while :; do
    emit || :
    if sleep "$INTERVAL"; then
        FAILS=0
    else
        FAILS=$((FAILS + 1))
        [ "$FAILS" -ge 30 ] && exit 0
    fi
done
