# syntax=docker/dockerfile:1

# ---- build (pure Go: no CGO, the blob store is filesystem-based) ----
FROM golang:1.26-bookworm AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/hanami ./cmd/hanami

# ---- runtime (debian-slim: ca-certificates for outbound HTTPS/wss) ----
FROM debian:bookworm-slim
# Match the container user to the host user (default 1000) so the bind-mounted
# config and the data volume are writable without a chmod.
ARG UID=1000
ARG GID=1000
RUN apt-get update \
    && apt-get install -y --no-install-recommends ca-certificates \
    && rm -rf /var/lib/apt/lists/* \
    && groupadd -g ${GID} hanami 2>/dev/null || true \
    && useradd -u ${UID} -g ${GID} -m -d /home/hanami hanami \
    && mkdir -p /data /etc/hanami \
    && chown -R ${UID}:${GID} /data
COPY --from=build /out/hanami /usr/local/bin/hanami
# Bake the example as the in-image default so a plain `docker run` works;
# docker-compose bind-mounts your real config.docker.toml over this.
COPY config.docker.toml.example /etc/hanami/config.toml
USER hanami
VOLUME /data
EXPOSE 8787
HEALTHCHECK --interval=30s --timeout=5s --start-period=10s --retries=3 \
    CMD ["hanami", "-config", "/etc/hanami/config.toml", "-health"]
ENTRYPOINT ["hanami", "-config", "/etc/hanami/config.toml"]
