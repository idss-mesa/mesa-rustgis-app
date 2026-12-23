#!/bin/sh
# rgis-gpu-entry.sh: start Ollama and load the model onto the GPU, then start the app as the CPU
# image does. The app never waits for the model, and a failed Ollama is started again.
#
# Ollama's own output goes to a file: the container log carries the metrics beacon's lines.
log=/tmp/ollama.log
# In a subshell: a redirection that fails on ":" itself ends the shell.
( : >"$log" ) 2>/dev/null || log=/dev/null
(
  while :; do
    /usr/local/bin/ollama serve >"$log" 2>&1
    echo "rgis-gpu-entry: ollama stopped (exit $?); starting it again" >&2
    sleep 5
  done
) </dev/null &
(
  for _ in 1 2 3 4 5 6 7 8 9 10 11 12 13 14 15 16 17 18 19 20 21 22 23 24 25 26 27 28 29 30; do
    /usr/local/bin/ollama list >/dev/null 2>&1 && break
    sleep 1
  done
  # One short answer, not just a load: the first one after a load takes the GPU half a minute more.
  if /usr/local/bin/ollama run --think=false "$RGIS_OLLAMA_MODEL" "Reply with OK." >/dev/null 2>&1; then
    echo "rgis-gpu-entry: $RGIS_OLLAMA_MODEL is ready"
    /usr/local/bin/ollama ps
  else
    echo "rgis-gpu-entry: could not load $RGIS_OLLAMA_MODEL" >&2
  fi
) </dev/null &
exec /opt/rustgis/bin/rgis-entry "$@"
