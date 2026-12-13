# syntax=docker/dockerfile:1

# Stage 1: Build reproducible static Go binary
FROM golang:1.27.5-trixie AS go-builder
WORKDIR /src

COPY go.mod go.sum ./
RUN go mod download

COPY cmd/ ./cmd/
COPY internal/ ./internal/
COPY migrations/ ./migrations/

ARG BUILD_REVISION=development
RUN CGO_ENABLED=0 GOOS=linux go build -trimpath \
    -ldflags="-s -w -X github.com/ansoraGROUP/dupabase/internal/server.BuildRevision=${BUILD_REVISION}" \
    -o /out/dupabase-server ./cmd/server

# Stage 2: Extract patched PostgreSQL 16-18 client ELF binaries and non-libc shared libraries
FROM postgres:16-trixie AS pg16
FROM postgres:17-trixie AS pg17
FROM postgres:18-trixie AS pg18

FROM debian:trixie-slim AS pg-client
COPY --from=pg16 /usr/lib/postgresql/16/bin/pg_dump /usr/lib/postgresql/16/bin/pg_restore /usr/lib/postgresql/16/bin/psql /pg-out/usr/lib/postgresql/16/bin/
COPY --from=pg17 /usr/lib/postgresql/17/bin/pg_dump /usr/lib/postgresql/17/bin/pg_restore /usr/lib/postgresql/17/bin/psql /pg-out/usr/lib/postgresql/17/bin/
COPY --from=pg18 /usr/lib/postgresql/18/bin/pg_dump /usr/lib/postgresql/18/bin/pg_restore /usr/lib/postgresql/18/bin/psql /pg-out/usr/lib/postgresql/18/bin/

COPY --from=pg16 /usr/lib/x86_64-linux-gnu/ /tmp/pglibs-16/
COPY --from=pg17 /usr/lib/x86_64-linux-gnu/ /tmp/pglibs-17/
COPY --from=pg18 /usr/lib/x86_64-linux-gnu/ /tmp/pglibs-18/
COPY --from=pg18 /lib/x86_64-linux-gnu/ /tmp/pgsyslibs-18/

RUN set -eux; \
    mkdir -p /pg-out/lib /pg-out/usr/bin; \
    cp /pg-out/usr/lib/postgresql/17/bin/* /pg-out/usr/bin/; \
    for v in 16 17 18; do \
      LD_LIBRARY_PATH="/tmp/pglibs-${v}:/tmp/pgsyslibs-18" \
      ldd /pg-out/usr/lib/postgresql/${v}/bin/pg_dump \
          /pg-out/usr/lib/postgresql/${v}/bin/pg_restore \
          /pg-out/usr/lib/postgresql/${v}/bin/psql \
        | awk '/=> \// {print $3}' | sort -u \
        | while read -r lib; do \
            base="$(basename "$lib")"; \
            case "$base" in \
              libc.so*|libm.so*|libdl.so*|libpthread.so*|librt.so*|libresolv.so*) ;; \
              *) cp -L "$lib" "/pg-out/lib/$base" ;; \
            esac; \
          done; \
    done; \
    rm -rf /tmp/pglibs-* /tmp/pgsyslibs-*

# Stage 3: Distroless Debian 13 non-root runtime (UID 65532, zero shell, zero package manager)
FROM gcr.io/distroless/base-debian13:nonroot

WORKDIR /app

COPY --from=go-builder --chown=65532:65532 /out/dupabase-server /app/dupabase-server
COPY --from=go-builder --chown=65532:65532 /src/migrations /app/migrations
COPY --from=pg-client --chown=65532:65532 /pg-out/usr/lib/postgresql /usr/lib/postgresql
COPY --from=pg-client --chown=65532:65532 /pg-out/usr/bin/ /usr/bin/
COPY --from=pg-client --chown=65532:65532 /pg-out/lib/ /usr/local/lib/pgclient/

ENV LD_LIBRARY_PATH=/usr/local/lib/pgclient
ENV IMPORT_TEMP_DIR=/tmp/imports

USER 65532:65532

EXPOSE 3333

HEALTHCHECK --interval=30s --timeout=5s --start-period=10s --retries=3 \
  CMD ["/app/dupabase-server", "-healthcheck"]

ENTRYPOINT ["/app/dupabase-server"]
