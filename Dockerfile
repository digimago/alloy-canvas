# alloy-canvas: one image with the server (UI embedded), alloy (for fmt/validate) and git.
ARG ALLOY_VERSION=v1.22.1

FROM node:24-alpine AS web
WORKDIR /src/web
COPY web/package.json web/package-lock.json ./
RUN npm ci --ignore-scripts
COPY web/ ./
RUN mkdir -p ../server/ui/dist && npm run build

FROM golang:1.27 AS server
WORKDIR /src
ENV GOWORK=off CGO_ENABLED=0
COPY go.mod go.sum ./
RUN go mod download
COPY catalog/ catalog/
COPY server/ server/
COPY --from=web /src/server/ui/dist/ server/ui/dist/
RUN go build -trimpath -ldflags="-s -w" -o /out/alloy-canvas ./server

FROM grafana/alloy:${ALLOY_VERSION} AS alloy

FROM debian:trixie-slim
RUN apt-get update \
 && apt-get install -y --no-install-recommends git openssh-client ca-certificates \
 && rm -rf /var/lib/apt/lists/* \
 && useradd --create-home --uid 10001 canvas
COPY --from=alloy /bin/alloy /usr/local/bin/alloy
COPY --from=server /out/alloy-canvas /usr/local/bin/alloy-canvas
COPY LICENSE THIRD_PARTY_NOTICES.md /usr/share/doc/alloy-canvas/
COPY testdata/alloy-examples/LICENSE /usr/share/doc/alloy-canvas/LICENSE.Apache-2.0
USER canvas
WORKDIR /work
ENV ALLOY_CANVAS_ROOT=/work ALLOY_CANVAS_ADDR=0.0.0.0:8080
EXPOSE 8080
HEALTHCHECK --interval=30s --timeout=3s CMD ["alloy-canvas", "-healthcheck"]
ENTRYPOINT ["alloy-canvas"]
