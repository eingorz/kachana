# Local testing only, see README.
FROM golang:1.27-alpine AS build
ARG VERSION=dev
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY cmd cmd
COPY internal internal
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w -X main.version=$VERSION" -o /out/kachana ./cmd/kachana && mkdir -m 700 /out/data

FROM scratch
COPY --from=build /out/kachana /kachana
COPY --from=build --chown=10001:10001 /out/data /data
USER 10001:10001
ENV KACHANA_DATA=/data KACHANA_ADDR=0.0.0.0
VOLUME /data
ENTRYPOINT ["/kachana"]
