# Kachana in a container, for those who prefer it to install.sh:
#
#   docker build -t kachana .
#   docker run -d --name kachana --restart unless-stopped --read-only \
#     -e KACHANA_URL=https://ducks.example.com -p 127.0.0.1:8080:8080 -v kachana-data:/data kachana
#   docker logs kachana                      # the link to the setup
#   docker exec kachana /kachana backup      # into /data/backups
#
# HTTPS is up to a reverse proxy; name its address in KACHANA_TRUSTED_PROXY. Or
# add -e KACHANA_TLS=auto -p 80:80 -p 443:443 for a certificate of its own.
# A new version is a new image with the same volume, not "kachana update".
# compose.yaml is something else: a local test with sample data.
FROM golang:1.27-alpine AS build
ARG VERSION=dev
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY cmd cmd
COPY internal internal
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w -X main.version=$VERSION" -o /out/kachana ./cmd/kachana && mkdir -m 700 /out/data

FROM scratch
# Notifications and certificates go over HTTPS.
COPY --from=build /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/
COPY --from=build /out/kachana /kachana
COPY --from=build --chown=10001:10001 /out/data /data
USER 10001:10001
ENV KACHANA_DATA=/data KACHANA_ADDR=0.0.0.0 KACHANA_IMAGE=1
VOLUME /data
EXPOSE 8080
HEALTHCHECK --interval=30s --timeout=6s --start-period=30s --start-interval=1s CMD ["/kachana", "health"]
ENTRYPOINT ["/kachana"]
