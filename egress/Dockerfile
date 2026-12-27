# The network filter for the machines (apply.sh).
FROM alpine:3.20
RUN apk add --no-cache iptables
COPY apply.sh /apply.sh
ENTRYPOINT ["/bin/sh", "/apply.sh"]
