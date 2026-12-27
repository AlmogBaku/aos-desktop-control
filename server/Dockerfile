# The server, with the console inside. Build it from the repository's root:
#   docker build -f server/Dockerfile -t aos-desktop-control .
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
RUN CGO_ENABLED=0 go build -ldflags="-s -w -X main.version=${VERSION}" -o /aos-desktop-control ./cmd/aos-desktop-control

FROM alpine:3.20
# The server is not root: iptables itself carries the one permission that the firewall needs.
RUN apk add --no-cache ca-certificates iptables && apk add --no-cache --virtual .setcap libcap-setcap \
    && setcap cap_net_admin+ep "$(readlink -f "$(command -v iptables-nft)")" && apk del .setcap
COPY --from=build /aos-desktop-control /aos-desktop-control
COPY --from=console /console/dist /usr/share/aos-desktop-control/console
USER nobody
ENTRYPOINT ["/aos-desktop-control"]
