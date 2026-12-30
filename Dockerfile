# Go server image: a single static binary on distroless. Game data is NOT baked
# in (the assets are large and licensed) — mount it at /assets at run time.
#
#   docker build -t voyage-go .
#   docker run --rm -p 8485:8485 -p 7585-7587:7585-7587 \
#     -e VOYAGE_DB='root@tcp(host.docker.internal:3307)/voyage' \
#     -e VOYAGE_ADMIN_PASSWORD=changeme \
#     -v "$HOME/voyage-monorepo/voyage-assets:/assets:ro" \
#     voyage-go -all
#
# See docs/SIDE-BY-SIDE.md and docs/RAILWAY.md.

FROM golang:1.26 AS build
WORKDIR /src

# Dependencies first, so a source change does not refetch them.
COPY go.mod go.sum ./
RUN go mod download

COPY . .
# CGO off: the MySQL driver is pure Go, so the result is a static binary.
RUN CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" \
    -o /out/voyaged ./cmd/voyaged

FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /out/voyaged /voyaged

# The login server and world 0's three channels (the dev ports).
EXPOSE 8485 7585 7586 7587

# ASSETS_PATH defaults to /assets; override with VOYAGE_ASSETS.
ENV ASSETS_PATH=/assets
ENTRYPOINT ["/voyaged"]
CMD ["-all"]
