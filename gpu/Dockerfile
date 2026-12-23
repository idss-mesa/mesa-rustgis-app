# MESA RustGIS (GPU): the RustGIS desktop application on the MESA KASM GPU desktop, for VICE.
#
# The web app (../latest) draws in the user's browser and cannot use a GPU on the server. This image
# runs upstream's native Linux build on the server's NVIDIA GPU, in a KasmVNC desktop on port 6901.
# The desktop, the agent CLIs, the Data Store tools and the metrics beacon are the base image's.
# Build it with `make build-gpu` (see ../Makefile).
FROM harbor.cyverse.org/vice/mesa-kasm:gpu@sha256:df13840994f699312e407b9c88b84808562f40e60045e9fde916f982de3e1107

ARG VERSION=dev
ARG RUSTGIS_TAG
ARG RUSTGIS_DEB_SHA256

LABEL org.label-schema.name="CyVerse VICE MESA RustGIS (GPU)" \
      org.label-schema.description="RustGIS desktop on the MESA KASM Ubuntu GPU desktop for CyVerse VICE" \
      org.label-schema.url="https://cyverse.org" \
      org.label-schema.vcs-url="https://github.com/idss-mesa/mesa-rustgis-app" \
      org.label-schema.vendor="CyVerse" \
      org.label-schema.version="${VERSION}" \
      org.label-schema.schema-version="1.0.0" \
      org.opencontainers.image.version="${VERSION}" \
      org.cyverse.mesa.rustgis.upstream-tag="${RUSTGIS_TAG}"

USER root
SHELL ["/bin/bash", "-o", "pipefail", "-c"]

# dpkg, not apt: every dependency is in the base, and a missing one must fail the build. The base's
# dpkg leaves out documentation, so the licence texts are taken from the package separately.
RUN install -d /opt/rustgis && \
    : "${RUSTGIS_TAG:?see UPSTREAM_REF; use make build-gpu}" "${RUSTGIS_DEB_SHA256:?see UPSTREAM_REF; use make build-gpu}" && \
    curl -fsSL --retry 3 -o /tmp/rustgis.deb \
      "https://github.com/opengeos/RustGIS/releases/download/${RUSTGIS_TAG}/rustgis_${RUSTGIS_TAG#v}_amd64.deb" && \
    echo "${RUSTGIS_DEB_SHA256}  /tmp/rustgis.deb" | sha256sum -c - && \
    dpkg -i /tmp/rustgis.deb && \
    dpkg-deb --fsys-tarfile /tmp/rustgis.deb | tar -xO ./usr/share/doc/rustgis/THIRD-PARTY-LICENSES.txt \
      > /opt/rustgis/THIRD-PARTY-LICENSES.txt && \
    test -s /opt/rustgis/THIRD-PARTY-LICENSES.txt && \
    rm /tmp/rustgis.deb && \
    test "$(rustgis --version | grep -o '[0-9][0-9.]*' | head -1)" = "${RUSTGIS_TAG#v}"

COPY egl-es-shim.c /opt/rustgis/src/egl-es-shim.c
RUN vgl=$(find /usr/lib /opt/VirtualGL -name libvglfaker.so -not -path '*32*' | head -1) && \
    install -d /opt/rustgis/lib && \
    gcc -O2 -Wall -Werror -shared -fPIC -Wl,-soname,egl-es-shim.so -o /opt/rustgis/lib/egl-es-shim.so \
      /opt/rustgis/src/egl-es-shim.c -Wl,--no-as-needed -Wl,--allow-shlib-undefined "$vgl" -ldl

# The menu entry starts the launcher; the same entry opens RustGIS with the desktop. The preference
# turns on RustGIS's own GPU map renderer, which is off by default.
COPY --chmod=755 rustgis-desktop.sh /usr/local/bin/rustgis-desktop
RUN sed -i 's/^Exec=rustgis/Exec=rustgis-desktop/' /usr/share/applications/rustgis.desktop && \
    grep -q '^Exec=rustgis-desktop %F$' /usr/share/applications/rustgis.desktop && \
    install -D -m 644 /usr/share/applications/rustgis.desktop /etc/xdg/autostart/rustgis.desktop && \
    install -d -o 1000 -g 1000 /home/kasm-user/Desktop /home/kasm-user/.config /home/kasm-user/.config/rustgis && \
    install -m 755 -o 1000 -g 1000 /usr/share/applications/rustgis.desktop /home/kasm-user/Desktop/rustgis.desktop && \
    echo '{"ui.map.gpu":"1"}' > /home/kasm-user/.config/rustgis/prefs.json && \
    chown 1000:1000 /home/kasm-user/.config/rustgis/prefs.json

USER 1000
