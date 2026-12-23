# MESA RustGIS (GPU): the web app of ../latest plus a local AI model for its AI Assistant, for VICE.
#
# The page and the Data Store panel are the CPU image's, and maps draw in the user's browser. The
# server's NVIDIA GPU runs Ollama, which listens on loopback only; rgis-host passes the assistant's
# calls to it (latest/server/ollama.go). Build it with `make build-gpu` (see ../Makefile), which
# builds the CPU image first.
ARG CPU_IMAGE

# Ollama, and NVIDIA's CUDA forward-compatibility driver for hosts on an older driver, come from the
# MESA GPU desktop image, where they are pinned and checksum-verified.
FROM harbor.cyverse.org/vice/mesa-kasm:gpu@sha256:df13840994f699312e407b9c88b84808562f40e60045e9fde916f982de3e1107 AS gpu-base

# ---- model: downloaded once here, so that a launch downloads nothing ----
FROM gpu-base AS model
ARG OLLAMA_MODEL
ARG OLLAMA_MODEL_SHA256
# hadolint ignore=DL3002
USER root
SHELL ["/bin/bash", "-o", "pipefail", "-c"]
# A model's tag can move, so its manifest (which names every other file by checksum) is checked.
RUN : "${OLLAMA_MODEL:?see gpu/MODEL; use make build-gpu}" "${OLLAMA_MODEL_SHA256:?see gpu/MODEL; use make build-gpu}" && \
    export OLLAMA_MODELS=/models OLLAMA_HOST=127.0.0.1:11434 && \
    { ollama.bin serve >/tmp/ollama.log 2>&1 & } && \
    curl -fsS --retry 30 --retry-delay 1 --retry-connrefused http://127.0.0.1:11434/api/version && \
    ollama.bin pull "${OLLAMA_MODEL}" >/dev/null 2>&1 && \
    echo "${OLLAMA_MODEL_SHA256}  /models/manifests/registry.ollama.ai/library/${OLLAMA_MODEL/:/\/}" | sha256sum -c - && \
    chmod -R u=rwX,go=rX /models

# ---- mesa: the MESA MCP server (metadata and vocabulary), for the assistant's mesa_* tools ----
# hadolint ignore=DL3006
FROM ${CPU_IMAGE} AS mesa
ARG MESA_MCP_COMMIT=7799332ace23b387efd7d4c4202ec10f2e74d1ba
# hadolint ignore=DL3002
USER root
RUN apt-get update && \
    apt-get install -y --no-install-recommends ca-certificates git python3 python3-venv && \
    rm -rf /var/lib/apt/lists/*
COPY mesa-requirements.txt /tmp/mesa-requirements.txt
RUN python3 -m venv /opt/mesa && \
    /opt/mesa/bin/pip install --no-cache-dir --only-binary :all: --require-hashes -r /tmp/mesa-requirements.txt && \
    /opt/mesa/bin/pip install --no-cache-dir --no-deps "git+https://github.com/idss-mesa/mesa-mcp@${MESA_MCP_COMMIT}" && \
    /opt/mesa/bin/pip check && \
    /opt/mesa/bin/pip uninstall -y pip && \
    /opt/mesa/bin/mesa-mcp --help >/dev/null

# hadolint ignore=DL3006
FROM ${CPU_IMAGE} AS runtime

ARG VERSION=dev
ARG OLLAMA_MODEL

LABEL org.label-schema.name="CyVerse VICE MESA RustGIS (GPU)" \
      org.label-schema.description="RustGIS web app with a CyVerse Data Store panel and a local AI model on the GPU, for CyVerse VICE" \
      org.label-schema.version="${VERSION}" \
      org.opencontainers.image.version="${VERSION}" \
      org.cyverse.mesa.rustgis.model="${OLLAMA_MODEL}"

USER root
RUN apt-get update && \
    apt-get install -y --no-install-recommends ca-certificates python3 && \
    rm -rf /var/lib/apt/lists/*
COPY --from=mesa /opt/mesa/ /opt/mesa/
COPY --from=gpu-base /usr/local/lib/ollama/ /usr/local/lib/ollama/
COPY --from=gpu-base /usr/local/bin/ollama /usr/local/bin/ollama.bin /usr/local/bin/cuda-probe /usr/local/bin/
COPY --from=gpu-base /usr/local/cuda-13.4/compat/ /usr/local/cuda-13.4/compat/
COPY --from=gpu-base /etc/profile.d/mesa-gpu-env.sh /etc/profile.d/mesa-gpu-env.sh
COPY --from=model /models/ /opt/ollama/models/

# The page gets one more script, which chooses this model in the assistant's settings.
COPY rustgis-ollama.js /opt/rustgis/app/host/rustgis-ollama.js
COPY --chmod=755 rgis-gpu-entry.sh /opt/rustgis/bin/rgis-gpu-entry
RUN app=/opt/rustgis/app && \
    sed -i "s|@MODEL@|${OLLAMA_MODEL}|" "$app/host/rustgis-ollama.js" && \
    sed -i 's|<link rel="stylesheet" href="/host/rustgis-host.css"|<script src="/host/rustgis-ollama.js"></script>&|' "$app/index.html" && \
    grep -q 'rustgis-ollama.js"></script><link rel="stylesheet" href="/host/rustgis-host.css"' "$app/index.html" && \
    chmod 644 "$app/host/rustgis-ollama.js" && \
    gzip -9 -k -f "$app/index.html" "$app/host/rustgis-ollama.js"

# One conversation at a time on one 16 GB GPU. The model stays loaded: nothing else uses the GPU.
ENV RGIS_VERSION=${VERSION} \
    RGIS_OLLAMA_URL=http://127.0.0.1:11434 \
    RGIS_OLLAMA_MODEL=${OLLAMA_MODEL} \
    RGIS_OLLAMA_REASONING=none \
    RGIS_MESA_MCP=/opt/mesa/bin/mesa-mcp \
    OLLAMA_HOST=127.0.0.1:11434 \
    OLLAMA_MODELS=/opt/ollama/models \
    OLLAMA_NOPRUNE=1 \
    OLLAMA_NO_CLOUD=1 \
    OLLAMA_CONTEXT_LENGTH=32768 \
    OLLAMA_FLASH_ATTENTION=1 \
    OLLAMA_KV_CACHE_TYPE=q8_0 \
    OLLAMA_KEEP_ALIVE=-1 \
    OLLAMA_NUM_PARALLEL=1 \
    OLLAMA_MAX_LOADED_MODELS=1

USER 1000:1000
ENTRYPOINT ["/opt/rustgis/bin/rgis-gpu-entry"]
