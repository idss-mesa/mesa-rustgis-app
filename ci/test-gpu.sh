#!/usr/bin/env bash
# test-gpu.sh IMAGE — smoke test of what the GPU image adds to the CPU image: the local AI model
# behind the AI Assistant. Run ci/test-cpu.sh on the same image for the rest (`make test-gpu` runs
# both). Needs an NVIDIA GPU and the container toolkit. GPU=<index> picks the device (default 0).
#
# Prints one PASS/FAIL line per check and exits non-zero if any check failed.
set -uo pipefail

img="${1:?usage: test-gpu.sh IMAGE}"
here="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
c="rgis-gputest-$$"
trap 'docker rm -f "$c" >/dev/null 2>&1; docker volume rm "$c" >/dev/null 2>&1' EXIT
fails=0
check() { # NAME EXPECTED ACTUAL
  if [ "$2" = "$3" ]; then echo "PASS  $1"; else echo "FAIL  $1: expected '$2', got '$3'"; fails=$((fails + 1)); fi
}

# No network: nothing may be
# downloaded at launch.
docker volume create "$c" >/dev/null
docker run --rm -i --user 0 -v "$c:/data-store" --entrypoint sh "$img" -s /data-store \
  < "$here/fixtures/make-data-store.sh" >/dev/null || { echo "FAIL could not build the fixture"; exit 1; }
docker run -d --name "$c" --user 1000 --network none -v "$c:/data-store" --gpus "device=${GPU:-0}" -e IPLANT_USER=rgistest \
  "$img" >/dev/null || exit 1
model=$(docker exec "$c" printenv RGIS_OLLAMA_MODEL)
# curl is not in the image; its network namespace is reached from a second container.
web() { docker run --rm -i --network "container:$c" --entrypoint curl "${CURL_IMAGE:-curlimages/curl:8.11.1}" -sS -m 100 "$@"; }

for _ in $(seq 20); do docker exec "$c" /opt/rustgis/bin/rgis-host healthcheck >/dev/null 2>&1 && break; sleep .5; done
check "the page is served before the model is ready" "200 0" \
  "$(web -o /dev/null -w '%{http_code}' http://localhost:8080/) $(docker logs "$c" 2>&1 | grep -c 'is ready$')"
check "the page chooses the model" 1 "$(web http://localhost:8080/host/rustgis-ollama.js | grep -c "model_ollama: \"$model\"")"
check "the settings script comes before the app" 1 \
  "$(web http://localhost:8080/ | grep -c 'rustgis-ollama.js"></script><link rel="stylesheet" href="/host/rustgis-host.css"')"
# RustGIS sends the assistant's requests without cookies; behind the DE's login they need one, and
# no other address may get one.
check "only the assistant's requests here carry the login cookie" "same-origin omit omit POST" \
  "$({ echo 'const seen = []; globalThis.location = { origin: "https://a.test" }; globalThis.localStorage = { getItem: () => "x" };
      globalThis.window = { fetch: (u, i) => seen.push(i) };'
    web http://localhost:8080/host/rustgis-ollama.js
    echo 'for (const u of ["https://a.test/ollama/v1/chat/completions", "https://a.test.evil/ollama/v1/x", "https://api.test/v1"])
      window.fetch(u, { method: "POST", credentials: "omit" });
      console.log(...seen.map((i) => i.credentials), seen[0].method);'
  } | docker run --rm -i --network none "${NODE_IMAGE:-node:22.23.4-slim@sha256:5ec23b7c622b00547753bc6ffd78085dd868a68aeb41c8e0a1418f033e13d96d}" -)"
check "gzip and plain pages agree" yes \
  "$([ "$(web http://localhost:8080/ | sha256sum)" = "$(web --compressed http://localhost:8080/ | sha256sum)" ] && echo yes)"

for _ in $(seq 180); do docker logs "$c" 2>&1 | grep -q 'is ready$\|could not load' && break; sleep 1; done
check "the model gets ready" 1 "$(docker logs "$c" 2>&1 | grep -c "$model is ready\$")"
check "the model is on the GPU" 1 "$(docker exec "$c" ollama ps | grep -c '100% GPU')"
check "the model is listed" "$model" "$(web http://localhost:8080/ollama/v1/models | jq -r '.data[].id')"

tool='[{"type":"function","function":{"name":"set_basemap","description":"Change the basemap","parameters":{"type":"object","properties":{"name":{"type":"string","enum":["ocean","midnight"]}},"required":["name"]}}}]'
ask() { jq -nc --arg m "$model" --argjson t "$tool" --argjson s "$1" '{model:$m,stream:$s,tools:$t,messages:[{role:"user",content:"Switch to the midnight basemap."}]}'; }
reply=$(ask false | web -H 'Content-Type: application/json' -H 'Origin: http://localhost:8080' -d @- http://localhost:8080/ollama/v1/chat/completions)
check "the model calls a tool" 'set_basemap midnight' \
  "$(jq -r '.choices[0].message.tool_calls[0].function | .name + " " + (.arguments | fromjson | .name)' <<<"$reply" 2>/dev/null)"
check "the model does not reason first" null "$(jq -r '.choices[0].message.reasoning' <<<"$reply" 2>/dev/null)"
check "replies stream" "1 1" \
  "$(ask true | web -N -H 'Content-Type: application/json' -d @- http://localhost:8080/ollama/v1/chat/completions | awk '/^data: \[DONE\]/{d++} /set_basemap/{t++} END{print d+0, t+0}')"
# As RustGIS asks: a run_command tool among the tools marks its assistant.
files=$(jq -nc --arg m "$model" --argjson t "${tool//set_basemap/run_command}" \
  '{model:$m,stream:true,tools:$t,messages:[{role:"system",content:"You are the assistant in a GIS."},{role:"user",content:"What files are in my home folder?"}]}' |
  web -N -H 'Content-Type: application/json' -d @- http://localhost:8080/ollama/v1/chat/completions |
  sed -n 's/^data: {/{/p' | jq -rj '.choices[]?.delta.content // empty')
check "the model reads the Data Store" "1 1" \
  "$(grep -c '› Listed /iplant/home/rgistest' <<<"$files") $(grep -v '›' <<<"$files" | grep -c 'points.geojson')"
check "the MESA server starts and has the tools used" 3 \
  "$( (echo '{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"t","version":"1"}}}'
      echo '{"jsonrpc":"2.0","method":"notifications/initialized"}'
      echo '{"jsonrpc":"2.0","id":2,"method":"tools/list"}'; sleep 4) |
    docker exec -i "$c" env -i HOME=/nonexistent PATH=/usr/bin:/bin /opt/mesa/bin/mesa-mcp 2>/dev/null |
    jq -r 'select(.id == 2) | .result.tools[].name' | grep -cx 'ds_get_metadata\|ds_search_metadata\|mesa_ols_search_terms')"
check "another analysis is refused" 403 \
  "$(ask false | web -o /dev/null -w '%{http_code}' -H 'Content-Type: application/json' -H 'Origin: https://x.cyverse.run' -d @- http://localhost:8080/ollama/v1/chat/completions)"
check "Ollama's own API is not reachable" 404 "$(web -o /dev/null -w '%{http_code}' http://localhost:8080/ollama/api/tags)"
check "Ollama listens on loopback only" 0100007F:2CAA \
  "$(docker exec "$c" cat /proc/net/tcp /proc/net/tcp6 | awk '$4 == "0A" && $2 ~ /:2CAA$/ {print $2}' | paste -sd,)"

# The server, not the model's runner, which has "ollama" in its name too.
docker exec "$c" pkill -f 'ollama[^ ]* serve$'
for _ in $(seq 180); do [ "$(docker logs "$c" 2>&1 | grep -c 'is ready$')" -ge 2 ] && break; sleep 1; done
check "Ollama is started again when it stops, with its model" "1 2 $model 1" \
  "$(docker logs "$c" 2>&1 | grep -c 'ollama stopped') $(docker logs "$c" 2>&1 | grep -c 'is ready$') $(web http://localhost:8080/ollama/v1/models | jq -r '.data[].id') $(docker exec "$c" ollama ps | grep -c '100% GPU')"
check "the metrics beacon lists the GPU" 1 \
  "$(docker logs "$c" 2>/dev/null | sed -n 's/^MESA_METRICS v1 //p' | tail -1 | jq -r '.gpus | length')"
check "Ollama's output stays out of the container log" 0 "$(docker logs "$c" 2>&1 | grep -c 'GIN\|llama_\|print_timing')"
s=$(date +%s)
docker stop -t 20 "$c" >/dev/null
check "it stops cleanly" "yes 0" "$([ $(($(date +%s) - s)) -lt 15 ] && echo yes) $(docker inspect -f '{{.State.ExitCode}}' "$c")"

[ "$fails" -eq 0 ] || { echo "FAIL $img: $fails checks failed"; exit 1; }
echo "PASS $img"
