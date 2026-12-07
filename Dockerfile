# FeralOS CI/dev image — the ursine ci/Containerfile pattern adapted to Go
# (Alpine 3.24, musl). ONE image: build, tests, static analysis, docs and
# the full gate run here (scripts/ci.sh = CMD). FeralOS is not a container
# app — this image only builds and verifies the binaries in the best
# conditions.
#
#   docker build -t feralos-ci .
#   docker run --rm feralos-ci bash scripts/ci.sh
FROM alpine:3.24

# Everything the gate needs that the 3.24 repositories ship (community is
# enabled by default: go, shellcheck, typos, editorconfig-checker, taplo,
# nodejs/npm all live there). NO language toolchain from a foreign base
# image anymore — the distro ships the Go toolchain; the LANGUAGE version
# pin lives in go.mod (`go 1.22` — a newer toolchain compiles it and the
# module files stay the single source of the language contract).
RUN apk add --no-cache \
    bash ca-certificates curl git go nodejs npm \
    shellcheck typos editorconfig-checker taplo yamllint \
    && rm -rf /var/cache/apk/*

# edge/testing is tagged explicitly so it cannot silently upgrade unrelated
# 3.24 packages. ONLY what 3.24 does not ship lands here (gitleaks — the
# same @edge/testing pick the ursine image makes).
RUN echo "@edge https://dl-cdn.alpinelinux.org/alpine/edge/testing" >> /etc/apk/repositories

RUN apk add --no-cache \
    gitleaks@edge \
    && rm -rf /var/cache/apk/*

# Pinned Go-language tools: the two linters the Alpine repositories do not
# package (go install = the language package manager, same philosophy as
# ursine's rustup/npm pins). GOTOOLCHAIN=auto: x/vuln v1.7.0 declares go
# >= 1.25 — the toolchain download happens once, inside this cached layer;
# the resulting BINARIES then analyze our go.mod-pinned modules with the
# local distro toolchain.
ENV GOBIN=/usr/local/bin
RUN go install github.com/golangci/golangci-lint/cmd/golangci-lint@v1.64.8 \
  && GOTOOLCHAIN=auto go install golang.org/x/vuln/cmd/govulncheck@v1.7.0 \
  && golangci-lint version \
  && govulncheck -version

# Pinned npm tool: the docs lint (ursine pattern — npm registry for the
# one tool neither apk nor go covers).
RUN npm install -g --prefix /usr markdownlint-cli2@0.24.0 \
    && npm cache clean --force

WORKDIR /src

# module layers first (cached until a go.mod/go.sum changes)
COPY src/go.mod src/go.sum src/
COPY tests/harness/go.mod tests/harness/go.sum tests/harness/
COPY tests/debug_run/go.mod tests/debug_run/go.sum tests/debug_run/
RUN cd src \
  && go mod download \
  && cd ../tests/harness && go mod download \
  && cd ../../tests/debug_run && go mod download

COPY . .

CMD ["bash", "scripts/ci.sh"]
