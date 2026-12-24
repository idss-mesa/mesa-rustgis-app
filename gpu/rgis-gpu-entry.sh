#!/bin/sh
# rgis-gpu-entry.sh: start Ollama and load the model onto the GPU, then start the app as the CPU
# image does. The app never waits for the model, and a failed Ollama is started again, with its
# model. RGIS_OLLAMA=off starts neither: ci/test-cpu.sh tests the rest of the image that way.
#
# Ollama's own output goes to a file: the container log carries the metrics beacon's lines.
log=/tmp/ollama.log
# In a subshell: a redirection that fails on ":" itself ends the shell.
( : >"$log" ) 2>/dev/null || log=/dev/null

# warm: wait for Ollama, then load the model.
warm() {
  i=0
  until /usr/local/bin/ollama list >/dev/null 2>&1; do
    i=$((i + 1))
    [ "$i" -lt 120 ] || break
    sleep 1
  done
  # One short answer, not just a load: the first one after a load takes the GPU half a minute more.
  if /usr/local/bin/ollama run --think=false "$RGIS_OLLAMA_MODEL" "Reply with OK." >/dev/null 2>&1; then
    echo "rgis-gpu-entry: $RGIS_OLLAMA_MODEL is ready"
    /usr/local/bin/ollama ps
  else
    echo "rgis-gpu-entry: could not load $RGIS_OLLAMA_MODEL" >&2
  fi
}

if [ "${RGIS_OLLAMA:-on}" != off ]; then
  (
    while :; do
      /usr/local/bin/ollama serve >"$log" 2>&1 &
      serve=$!
      warm &
      warming=$!
      wait "$serve"
      echo "rgis-gpu-entry: ollama stopped (exit $?); starting it again" >&2
      kill "$warming" 2>/dev/null
      sleep 5
    done
  ) </dev/null &
fi
exec /opt/rustgis/bin/rgis-entry "$@"
