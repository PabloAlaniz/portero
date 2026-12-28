# syntax=docker/dockerfile:1
#
# Imagen con la CLI y Chromium (para --fetcher browser).
#
#   docker build -t portero .
#   docker run --rm -v "$PWD/out:/data" portero search --location palermo -o /data/palermo.jsonl
#   docker run --rm -v "$PWD:/data" portero watch -c /data/searches.yaml
#
# Corre como usuario sin privilegios en /data. Adentro del contenedor Chrome
# va sin sandbox (PORTERO_BROWSER_NO_SANDBOX): el sandbox necesita crear
# namespaces que Docker no permite por defecto, y el contenedor ya aísla.

FROM golang:1.27-bookworm AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN --mount=type=cache,target=/go/pkg/mod go mod download
COPY . .
ARG VERSION=dev
# Caché de módulos y de compilación entre builds: con `docker compose watch`
# un cambio en el código se recompila en segundos.
RUN --mount=type=cache,target=/go/pkg/mod --mount=type=cache,target=/root/.cache/go-build \
    CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -X main.version=${VERSION}" -o /out/portero ./cmd/portero

FROM debian:bookworm-slim
RUN apt-get update \
 && apt-get install -y --no-install-recommends chromium ca-certificates fonts-liberation tzdata \
 && rm -rf /var/lib/apt/lists/* \
 && useradd --create-home --uid 10001 portero \
 && mkdir /data && chown portero /data
ENV PORTERO_BROWSER_PATH=/usr/bin/chromium \
    PORTERO_BROWSER_NO_SANDBOX=1 \
    PORTERO_CHECKPOINT_DIR=/data/.portero/checkpoints \
    TZ=America/Argentina/Buenos_Aires
COPY --from=build /out/portero /usr/local/bin/portero
USER portero
WORKDIR /data
ENTRYPOINT ["portero"]
CMD ["--help"]
