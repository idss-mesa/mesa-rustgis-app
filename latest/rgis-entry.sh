#!/bin/sh
# rgis-entry.sh: start the MESA metrics beacon, then hand the process over to tini and rgis-host.
#
# The beacon prints one MESA_METRICS line to the container log every 10 s; the MESA Portal draws
# its Analyses > Monitor > Usage charts from them. It opens no port and can fail without any effect
# on the app. MESA_METRICS_DISABLE=1 turns it off.
if [ -x /usr/local/bin/mesa-metrics.sh ]; then /usr/local/bin/mesa-metrics.sh </dev/null & fi
exec /usr/bin/tini -g -- /opt/rustgis/bin/rgis-host "$@"
