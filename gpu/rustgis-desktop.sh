#!/bin/bash
# rustgis-desktop [files...]: start the RustGIS desktop on the GPU, or in software without one.
#
# RustGIS's own choice (Vulkan) crashes here: Vulkan cannot present to the KasmVNC display. OpenGL
# through VirtualGL can; egl-es-shim.c says why it needs the preload. Set RUSTGIS_RENDER=software to
# skip the GPU.
set -u
app=/usr/bin/rustgis
shim=/opt/rustgis/lib/egl-es-shim.so
vglrun=/opt/VirtualGL/bin/vglrun
log="${XDG_RUNTIME_DIR:-/tmp}/rustgis-desktop.log"
cd "$HOME/data-store" 2>/dev/null || cd "$HOME" || exit 1

# Data Store folders in the sidebar of the file dialogs. Entries the user already has are kept.
bookmarks="$HOME/.config/gtk-3.0/bookmarks"
bookmark() { # DIR LABEL
  [ -d "$1" ] || return 0
  grep -qsF "file://$1 " "$bookmarks" || printf 'file://%s %s\n' "$1" "$2" >>"$bookmarks"
}
if mkdir -p "${bookmarks%/*}"; then
  [ -n "${IPLANT_USER:-}" ] && bookmark "/data-store/iplant/home/$IPLANT_USER" "My Data Store"
  bookmark /data-store/iplant/home/shared "Community Data"
fi

if [ "${RUSTGIS_RENDER:-auto}" != software ] && [ -e /dev/nvidiactl ] && [ -x "$vglrun" ]; then
  start=$SECONDS
  "$vglrun" -d "${VGL_DISPLAY:-egl}" env LD_PRELOAD="$shim:libdlfaker.so:libvglfaker.so" \
    "$app" --backend gl "$@" 2>"$log"
  status=$?
  # Only a failure to start falls back; a later crash must not silently reopen the program.
  if [ "$status" -eq 0 ] || [ $((SECONDS - start)) -ge 15 ]; then exit "$status"; fi
  echo "rustgis-desktop: could not start on the GPU (exit $status, see $log); using software drawing" >&2
fi
exec env __EGL_VENDOR_LIBRARY_FILENAMES=/usr/share/glvnd/egl_vendor.d/50_mesa.json "$app" --backend gl "$@"
