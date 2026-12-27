# aos-desktop egress filter — applies the DOCKER-USER rules for the workspace subnets (API.md §8).
FROM alpine:3.20
RUN apk add --no-cache iptables
COPY apply.sh /apply.sh
ENTRYPOINT ["/bin/sh", "/apply.sh"]
