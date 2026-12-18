# Linux test image approximating the ubuntu-latest CI runner: Ubuntu 24.04
# with apt's older /usr/bin/go kept behind go.dev's toolchain, GOTOOLCHAIN=local,
# and no yardr-specific tools.
FROM ubuntu:24.04

ARG GO_VERSION

# Keep apt's golang-go so /usr/bin/go holds an older Go, as on CI's runner.
# jq, curl, gcc, file and libc6-dev are standard on ubuntu-latest and needed by
# contrib tests (demo-line, shot), packs' thread commands and go test -race.
RUN DEBIAN_FRONTEND=noninteractive apt-get update \
    && apt-get install -y --no-install-recommends \
        ca-certificates \
        curl \
        file \
        gcc \
        git \
        golang-go \
        jq \
        libc6-dev \
    && rm -rf /var/lib/apt/lists/*

# Unpack go.dev's toolchain at the version go.mod names into /usr/local/go,
# verifying its published sha256. dpkg's architecture matches go.dev's names
# (amd64, arm64), so manual --platform linux/amd64 builds work too.
RUN test -n "$GO_VERSION" \
    && arch=$(dpkg --print-architecture) \
    && tarball="go${GO_VERSION}.linux-${arch}.tar.gz" \
    && curl -fsSL "https://go.dev/dl/${tarball}" -o "/tmp/${tarball}" \
    && sha=$(curl -fsSL "https://dl.google.com/go/${tarball}.sha256") \
    && printf '%s  /tmp/%s\n' "$sha" "$tarball" | sha256sum -c - \
    && rm -rf /usr/local/go \
    && tar -C /usr/local -xzf "/tmp/${tarball}" \
    && rm -f "/tmp/${tarball}"

ENV PATH=/usr/local/go/bin:/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin \
    GOTOOLCHAIN=local \
    GOMODCACHE=/home/ubuntu/go/pkg/mod \
    GOCACHE=/home/ubuntu/.cache/go-build

# Pre-create cache mount points owned by ubuntu so newly created Docker named
# volumes inherit non-root ownership, and trust the bind-mounted /src repo.
RUN git config --system safe.directory /src \
    && mkdir -p /home/ubuntu/go/pkg/mod /home/ubuntu/.cache/go-build /src \
    && chown -R ubuntu:ubuntu /home/ubuntu/go /home/ubuntu/.cache /src

USER ubuntu
WORKDIR /src
