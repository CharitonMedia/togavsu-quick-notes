# Quick Notes module image. Build from the repository root: docker build -t togavsu-quick-notes .

# Build stage: Ubuntu 26.04 with the official Go tarball, checked against its published checksum.
FROM ubuntu:26.04@sha256:6a06111c3b0a8600feadb270aec771dc239bf407b25625f93f44ab00e11f4d3c AS build
ARG TARGETARCH
ARG GO_VERSION=1.27.5
ARG GO_SHA256_AMD64=174b28eaedab04ef98bf14ee72d24122d14f66fcde618c76028b61d9f88fff91
ARG GO_SHA256_ARM64=6646f0fca41f88090aef3ebbfc2b93a80b33c329f16f8a140302809eea0ebbdb
ENV DEBIAN_FRONTEND=noninteractive
RUN apt-get update \
 && apt-get upgrade -y \
 && apt-get install -y --no-install-recommends ca-certificates curl tzdata \
 && rm -rf /var/lib/apt/lists/*
RUN set -eu; \
    arch="${TARGETARCH:-$(dpkg --print-architecture)}"; \
    case "$arch" in \
      amd64) sum="$GO_SHA256_AMD64" ;; \
      arm64) sum="$GO_SHA256_ARM64" ;; \
      *) echo "no Go checksum pinned for $arch" >&2; exit 1 ;; \
    esac; \
    curl -fsSL -o /tmp/go.tar.gz "https://go.dev/dl/go${GO_VERSION}.linux-${arch}.tar.gz"; \
    echo "$sum  /tmp/go.tar.gz" | sha256sum -c -; \
    tar -C /usr/local -xzf /tmp/go.tar.gz; \
    rm /tmp/go.tar.gz
ENV PATH=/usr/local/go/bin:$PATH \
    GOTOOLCHAIN=local
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/quick-notes ./cmd/quick-notes
# Everything the final image holds besides the binary, laid out as it sits there: the CA
# certificates, the time zone data, the license files of those two Ubuntu packages, and
# an empty /tmp.
RUN set -eu; \
    mkdir -p /out/root/etc/ssl/certs /out/root/usr/share/doc/ca-certificates /out/root/usr/share/doc/tzdata; \
    cp /etc/ssl/certs/ca-certificates.crt /out/root/etc/ssl/certs/ca-certificates.crt; \
    cp -a /usr/share/zoneinfo /out/root/usr/share/zoneinfo; \
    cp -L /usr/share/doc/ca-certificates/copyright /out/root/usr/share/doc/ca-certificates/copyright; \
    cp -L /usr/share/doc/tzdata/copyright /out/root/usr/share/doc/tzdata/copyright; \
    mkdir /out/root/tmp; \
    chmod 1777 /out/root/tmp

# Final stage: no operating system. The module runs no other program.
FROM scratch
COPY --from=build /out/root/ /
COPY --from=build /out/quick-notes /quick-notes
USER 65532:65532
EXPOSE 8080
ENTRYPOINT ["/quick-notes", "serve"]
