# The image Takt's own checks and tests run in, on any machine (amd64 or
# arm64): the Go toolchain go.mod asks for, git, zip for release archives, and Chromium for the
# dashboard layout tests. Not shipped anywhere; releases build elsewhere.
FROM docker.io/library/golang:1.27.5-bookworm
RUN apt-get update && \
    apt-get install -y --no-install-recommends chromium git sqlite3 zip && \
    rm -rf /var/lib/apt/lists/*
