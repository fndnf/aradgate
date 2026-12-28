# AradGate multi-stage build. Run from the repository root (requires BuildKit):
#   docker build -f docker/Dockerfile -t aradgate:dev .
#
#   web-builder  React admin console            -> /src/web/dist
#   win-builder  Windows launchers + assist DLL -> /out/client-bins
#   go-builder   server and CLI                 -> /out
#   runtime      minimal image with all of the above
#
# Every builder runs natively on the build machine and cross-compiles, so multi-platform
# images need no emulation. The Windows binaries are plain compiler output: they are
# never packed, obfuscated or patched, neither here nor at runtime.

# ---------------------------------------------------------------- Web console
FROM --platform=$BUILDPLATFORM node:20-alpine AS web-builder
WORKDIR /src/web

COPY web/package*.json ./
RUN --mount=type=cache,target=/root/.npm \
    if [ -f package-lock.json ]; then npm ci; else npm install; fi

# Staged through /tmp so that a node_modules directory from the host can never
# replace the one installed above.
COPY web/ /tmp/web/
RUN rm -rf /tmp/web/node_modules /tmp/web/dist \
 && cp -R /tmp/web/. . \
 && npm run build

# ---------------------------------------------------------------- Windows binaries
FROM --platform=$BUILDPLATFORM mstorsjo/llvm-mingw:latest AS win-builder
ARG RUST_VERSION=1.92.0
ENV RUSTUP_HOME=/opt/rustup CARGO_HOME=/opt/cargo
ENV PATH=/opt/cargo/bin:$PATH
RUN curl --proto '=https' --tlsv1.2 -fsSL https://sh.rustup.rs -o /tmp/rustup-init.sh \
 && sh /tmp/rustup-init.sh -y --no-modify-path --profile minimal \
      --default-toolchain "$RUST_VERSION" \
      --target x86_64-pc-windows-gnullvm \
      --target aarch64-pc-windows-gnullvm \
 && rm /tmp/rustup-init.sh

# Linkers and the statically linked unwinder are configured in .cargo/config.toml.
# Files are listed one by one to keep a local target/ directory out of the build.
WORKDIR /src/client/launcher
COPY client/launcher/Cargo.toml client/launcher/Cargo.lock client/launcher/build.rs ./
COPY client/launcher/.cargo/ ./.cargo/
COPY client/launcher/resources/ ./resources/
COPY client/launcher/src/ ./src/
RUN --mount=type=cache,target=/opt/cargo/registry \
    --mount=type=cache,target=/src/client/launcher/target \
    set -eu; \
    export ARADGATE_REQUIRE_RESOURCES=1; \
    mkdir -p /out/client-bins; \
    cargo build --release --locked \
      --target x86_64-pc-windows-gnullvm \
      --target aarch64-pc-windows-gnullvm; \
    cp target/x86_64-pc-windows-gnullvm/release/aradgate-launcher.exe \
      /out/client-bins/aradgate-launcher-windows-amd64.exe; \
    cp target/aarch64-pc-windows-gnullvm/release/aradgate-launcher.exe \
      /out/client-bins/aradgate-launcher-windows-arm64.exe

# DNF.exe is a 32-bit process on every Windows architecture, so the DLL is always x86.
WORKDIR /src/client/assist
COPY client/assist/ijl15.def ./
COPY client/assist/src/ ./src/
RUN i686-w64-mingw32-gcc -shared -O2 -Wall -Wextra -Werror \
      -o /out/client-bins/ijl15-x86.dll src/*.c ijl15.def

# Fail the build on a wrong architecture, if the marker by which the launcher recognises
# its own ijl15.dll is missing, or if a toolchain runtime DLL that players do not have
# slipped into the import tables.
RUN set -eu; cd /out/client-bins; \
    expect() { llvm-readobj --file-headers "$1" | grep -q "Machine: $2 "; }; \
    expect aradgate-launcher-windows-amd64.exe IMAGE_FILE_MACHINE_AMD64; \
    expect aradgate-launcher-windows-arm64.exe IMAGE_FILE_MACHINE_ARM64; \
    expect ijl15-x86.dll IMAGE_FILE_MACHINE_I386; \
    llvm-readobj --coff-exports ijl15-x86.dll > /tmp/exports; \
    for name in GetLibVersion Init Free Read Write ErrorStr; do \
      grep -q "Name: ijl$name\$" /tmp/exports || { echo "ijl$name is not exported" >&2; exit 1; }; \
    done; \
    grep -aqF ARADGATE_IJL15_PROXY ijl15-x86.dll || { \
      echo 'ARADGATE_PROXY_MARKER is missing from ijl15-x86.dll' >&2; exit 1; \
    }; \
    llvm-readobj --coff-imports ./* > /tmp/imports; \
    if grep -iE 'Name: lib.*\.dll' /tmp/imports; then \
      echo 'unexpected runtime DLL dependency' >&2; exit 1; \
    fi; \
    sha256sum ./*

# ---------------------------------------------------------------- Server and CLI
FROM --platform=$BUILDPLATFORM golang:1.24-alpine AS go-builder
WORKDIR /src/server

COPY server/go.mod server/go.sum* ./
RUN --mount=type=cache,target=/go/pkg/mod go mod download

COPY server/ ./
RUN rm -rf webdist/assets
COPY --from=web-builder /src/web/dist/ ./webdist/

ARG TARGETOS TARGETARCH
RUN --mount=type=cache,target=/go/pkg/mod \
    --mount=type=cache,target=/root/.cache/go-build \
    CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH \
    go build -trimpath -o /out/ ./cmd/aradgate-server ./cmd/aradgate

# ---------------------------------------------------------------- Runtime
FROM alpine:3.21 AS runtime
RUN apk add --no-cache ca-certificates tzdata \
 && mkdir -p /data /game-data
WORKDIR /app
COPY --from=win-builder /out/client-bins/ /opt/aradgate/client-bins/
COPY --from=go-builder /out/aradgate-server /out/aradgate /usr/local/bin/
EXPOSE 8080
VOLUME ["/data"]
ENTRYPOINT ["/usr/local/bin/aradgate-server"]
