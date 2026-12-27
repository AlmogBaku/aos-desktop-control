# The server, with the console inside. Build it from the repository's root:
#   docker build -f server/Dockerfile -t aos-desktop .
FROM oven/bun:1 AS console
WORKDIR /console
COPY console/package.json console/bun.lock ./
RUN bun install --frozen-lockfile
COPY console/ .
RUN bun run build

FROM golang:1.27 AS build
WORKDIR /src
COPY server/go.mod server/go.sum ./
RUN go mod download
COPY server/ .
ARG VERSION=dev
RUN CGO_ENABLED=0 go build -ldflags="-s -w -X main.version=${VERSION}" -o /aos-desktop ./cmd/aos-desktop

FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /aos-desktop /aos-desktop
COPY --from=console /console/dist /usr/share/aos-desktop/console
ENTRYPOINT ["/aos-desktop"]
