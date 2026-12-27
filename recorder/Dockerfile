# aos-recorder image — build context is the REPO ROOT (needs recorder/ and console/).
#   docker build -f recorder/Dockerfile -t aos-recorder .
# Configuration is passed exclusively via AOS_DESKTOP_* environment variables at runtime
# (API.md §8). No secrets are baked in; the recorder holds none.

FROM oven/bun:1 AS console
WORKDIR /console
COPY console/package.json console/bun.lock* ./
RUN bun install --frozen-lockfile || bun install
COPY console/ .
RUN bun run build

FROM golang:1.25 AS build
WORKDIR /src
COPY recorder/go.mod recorder/go.sum ./
RUN go mod download
COPY recorder/ .
ARG VERSION=dev
RUN CGO_ENABLED=0 go build -ldflags="-s -w -X main.version=${VERSION}" -o /aos-recorder ./cmd/aos-recorder

FROM busybox:stable AS dirs
RUN mkdir -p /seed/recordings && chown 10001:10010 /seed/recordings && chmod 0750 /seed/recordings

FROM gcr.io/distroless/static-debian12:nonroot
# uid 10001 (recorder) / gid 10010 (aos-desktop): SO_PEERCRED on workspace.sock checks 10001;
# recordings are 0750 recorder:aos-desktop so the archiver's host user (in gid 10010) can pull.
# The pre-owned directory seeds the named volume's ownership on first mount.
COPY --from=dirs --chown=10001:10010 /seed/recordings /var/lib/aos-desktop/recordings
USER 10001:10010
COPY --from=build /aos-recorder /aos-recorder
COPY --from=console /console/dist /console
ENV AOS_DESKTOP_CONSOLE_DIR=/console
ENTRYPOINT ["/aos-recorder"]
