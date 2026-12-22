# Built from the repository root, because the binary bundles apps/admin:
#   fly deploy --config server/fly.toml
FROM golang:1.25 AS builder

WORKDIR /src/server

COPY server/go.mod server/go.sum ./
COPY apps/admin/go.mod ../apps/admin/
RUN go mod download

# IP-to-city database for /api/location/approximate (DB-IP City Lite, about
# 130 MB, not committed). GEOIP_EDITION only busts this layer's cache: the
# deploy workflow passes the current month so a new edition is picked up once
# a month, and other deploys reuse the cached layer. It sits before the covers
# layer so a catalog change does not download the database again. A failed
# download only warns: the server answers 204 without the database.
ARG GEOIP_EDITION=
COPY server/cmd/geoip-sync ./cmd/geoip-sync
RUN echo "geoip edition: ${GEOIP_EDITION:-latest}" && go run ./cmd/geoip-sync

# Cover images are not committed (public repo); fetch the ones listed in
# covers_catalog.json from Drive. Kept in its own layer that depends only on
# the catalog and the sync tool, so the download re-runs only when the
# catalog changes — code-only deploys reuse the cached layer.
COPY server/covers_catalog.json ./
COPY server/cmd/covers-sync ./cmd/covers-sync
RUN go run ./cmd/covers-sync -fetch

COPY apps/admin ../apps/admin
COPY server ./
RUN CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -o /out/server .

FROM gcr.io/distroless/base-debian12

WORKDIR /app
COPY --from=builder /out/server /app/server
COPY --from=builder /src/server/assets /app/assets

EXPOSE 8080

CMD ["/app/server"]
