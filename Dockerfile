# syntax=docker/dockerfile:1

FROM golang:1.26-alpine@sha256:4d2cf55d41880773be5cf6ad35fbdd53d3555d44e476a7892594482eac973bbe AS build
RUN apk add --no-cache ca-certificates
WORKDIR /src

COPY go.mod go.sum ./
RUN go mod download

COPY cmd ./cmd
COPY internal ./internal
COPY pkg ./pkg
ARG TARGETARCH=amd64
RUN CGO_ENABLED=0 GOOS=linux GOARCH=${TARGETARCH} go build -trimpath -ldflags="-s -w" -o /out/raider ./cmd/raider \
    && mkdir -p /out/data

FROM scratch

ENV ASPNETCORE_HTTP_PORTS=8080 \
    RAIDER_STATIC_DIR=/wwwroot \
    TMPDIR=/tmp \
    GOMEMLIMIT=96MiB

COPY --from=build /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/ca-certificates.crt
COPY --from=build /out/raider /raider
COPY wwwroot /wwwroot
COPY --from=build --chown=1654:1654 /out/data /data

USER 1654:1654
EXPOSE 8080
HEALTHCHECK --interval=30s --timeout=5s --start-period=15s --retries=3 \
    CMD ["/raider", "--healthcheck", "http://127.0.0.1:8080/health/live"]

ENTRYPOINT ["/raider"]
