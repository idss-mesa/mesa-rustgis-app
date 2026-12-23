#!/usr/bin/env bash
# test-gpu.sh IMAGE — smoke test of the GPU desktop image, started the way VICE starts it (uid 1000,
# a fixture Data Store at /data-store), once with a GPU and once without, side by side.
# Needs an NVIDIA GPU and the container toolkit. GPU=<index> picks the device (default 0).
#
# Prints one PASS/FAIL line per check and exits non-zero if any check failed.
set -uo pipefail

img="${1:?usage: test-gpu.sh IMAGE}"
here="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
run="rgis-gputest-$$"
vol="$run-data"
tmp="$(mktemp -d)"
cleanup() {
  docker rm -f "$run-gpu" "$run-soft" >/dev/null 2>&1
  docker volume rm "$vol" >/dev/null 2>&1
  rm -rf "$tmp"
}
trap cleanup EXIT

docker volume create "$vol" >/dev/null
docker run --rm -i --user 0 -v "$vol:/data-store" --entrypoint sh "$img" -s /data-store \
  < "$here/fixtures/make-data-store.sh" >/dev/null || { echo "FAIL could not build the fixture"; exit 1; }

# Runs inside the desktop; prints name=value lines.
cat > "$tmp/probe.sh" <<'EOF'
export DISPLAY=:1 XAUTHORITY="$HOME/.Xauthority"
# colours: distinct colours on the screen. A blank or see-through window leaves only the desktop's.
shot() { ffmpeg -loglevel error -y -f x11grab -i :1 -frames:v 1 -vf crop=700:450:300:260 -f rawvideo -pix_fmt rgb24 "$1"; }
colour() { python3 - "$1" <<'PY'
import collections, sys
d = open(sys.argv[1], "rb").read()
c = collections.Counter(zip(d[0::3], d[1::3], d[2::3])); n = len(d) // 3
sea = sum(v for (r, g, b), v in c.items() if abs(r - 156) < 14 and abs(g - 196) < 14 and abs(b - 224) < 14)
print("yes" if sea / n > 0.2 and len(c) > 200 else "no (%d colours, %.2f sea)" % (len(c), sea / n))
PY
}
win() { xdotool search --onlyvisible --name "$1" 2>/dev/null | tail -1; }
for _ in $(seq 120); do w=$(win 'World Atlas - RustGIS$'); [ -n "$w" ] && break; sleep .5; done
sleep 6
p=$(pgrep -x rustgis)
echo "started=$([ -n "$w" ] && echo yes || echo no)"
echo "one=$(pgrep -xc rustgis)"
echo "nvidia=$(grep -q libnvidia-eglcore "/proc/$p/maps" && echo yes || echo no)"
echo "shim=$(grep -q egl-es-shim "/proc/$p/maps" && echo yes || echo no)"
shot /tmp/s1.raw
echo "map=$(colour /tmp/s1.raw)"
echo "bookmarks=$(cut -d' ' -f2- "$HOME/.config/gtk-3.0/bookmarks" | paste -sd,)"
# Pan while the GPU is sampled.
if command -v nvidia-smi >/dev/null && [ -e /dev/nvidiactl ]; then
  (for _ in 1 2 3 4 5; do nvidia-smi --query-gpu=utilization.gpu --format=csv,noheader,nounits; sleep .8; done | sort -n | tail -1 > /tmp/util) &
fi
xdotool windowactivate --sync "$w" mousemove 600 480 mousedown 1
for k in $(seq 45); do xdotool mousemove $((600 + (k % 20) * 12)) $((480 + (k % 10) * 10)); sleep .1; done
xdotool mouseup 1
wait
echo "busy=$([ "$(cat /tmp/util 2>/dev/null || echo 0)" -gt 5 ] && echo yes || echo no)"
# Open a Data Store file through the file dialog.
xdotool key ctrl+o
sleep 3
xdotool key ctrl+l
sleep 1
xdotool type --delay 20 "/data-store/iplant/home/rgistest/points.geojson"
sleep 1
xdotool key Return
sleep 5
echo "opened=$(wmctrl -l | sed -n 's/^[^ ]* *0 [^ ]* //p' | paste -sd'|')"
ffmpeg -loglevel error -y -f x11grab -i :1 -frames:v 1 /tmp/s2.png
echo "alive=$(pgrep -xc rustgis)"
EOF

one() { # NAME DOCKER_ARGS...
  local name=$1
  shift
  docker run -d --name "$name" --user 1000 --shm-size=1g -e IPLANT_USER=rgistest \
    -e VNC_PW="t$RANDOM$RANDOM" -v "$vol:/data-store" -p 127.0.0.1::6901 "$@" "$img" >/dev/null || return 1
  docker cp -q "$tmp/probe.sh" "$name:/tmp/probe.sh"
  timeout 150 docker exec "$name" bash /tmp/probe.sh > "$tmp/$name.out" 2>"$tmp/$name.err"
  docker cp -q "$name:/tmp/s2.png" "$tmp/$name.png"
  echo "web=$(curl -ks -m 10 -o /dev/null -w '%{http_code}' "https://$(docker port "$name" 6901/tcp | head -1)/")" >> "$tmp/$name.out"
  docker logs "$name" 2>/dev/null | grep -a '^MESA_METRICS v1 {' | tail -1 > "$tmp/$name.metrics"
}
one "$run-gpu" --gpus "device=${GPU:-0}" &
one "$run-soft" &
wait

fails=0
check() { # NAME EXPECTED ACTUAL
  if [ "$2" = "$3" ]; then echo "PASS  $1"; else echo "FAIL  $1: expected '$2', got '$3'"; fails=$((fails + 1)); fi
}
get() { sed -n "s/^$2=//p" "$tmp/$run-$1.out"; }
for m in gpu soft; do
  want=$([ $m = gpu ] && echo yes || echo no)
  check "$m: RustGIS opens with the desktop" yes "$(get $m started)"
  check "$m: one copy runs" 1 "$(get $m one)"
  check "$m: uses the NVIDIA driver" "$want" "$(get $m nvidia)"
  check "$m: uses the EGL shim" "$want" "$(get $m shim)"
  check "$m: the map is on the screen" yes "$(get $m map)"
  check "$m: the GPU is busy while panning" "$want" "$(get $m busy)"
  check "$m: Data Store folders in the file dialogs" "My Data Store,Community Data" "$(get $m bookmarks)"
  # RustGIS marks a changed map with a dot in its title.
  check "$m: Open adds a Data Store file to the map" yes "$(get $m opened | sed 's/.*World Atlas • - RustGIS.*/yes/')"
  check "$m: still running after opening a file" 1 "$(get $m alive)"
  check "$m: desktop answers on 6901" yes "$(get $m web | sed 's/^\(200\|401\)$/yes/')"
  check "$m: metrics beacon lists the GPUs" "$([ $m = gpu ] && echo 1 || echo 0)" \
    "$(sed 's/^MESA_METRICS v1 //' "$tmp/$run-$m.metrics" | jq -r '.gpus | length' 2>/dev/null)"
  cat "$tmp/$run-$m.err"
done
if [ -n "${KEEP:-}" ]; then cp "$tmp/$run-gpu.png" "$KEEP/open-gpu.png"; cp "$tmp/$run-soft.png" "$KEEP/open-soft.png"; fi
[ "$fails" -eq 0 ] || { echo "FAIL $img: $fails checks failed"; exit 1; }
echo "PASS $img"
