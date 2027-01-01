# syntax=docker/dockerfile:1

FROM golang:1.27-alpine AS builder

RUN apk add --no-cache build-base zeromq-dev

WORKDIR /src

# Download dependencies in a separate layer, so they are cached between builds
COPY go.mod go.sum ./
RUN --mount=type=cache,target=/go/pkg/mod go mod download

COPY . .
RUN --mount=type=cache,target=/go/pkg/mod \
    --mount=type=cache,target=/root/.cache/go-build \
    CGO_ENABLED=1 go build -trimpath -tags timetzdata -ldflags '-s -w' -o /out/ . ./cmd/gotrain-bridge

# The bridge has its own image: docker build --target bridge .
FROM alpine:3 AS bridge

RUN apk add --no-cache zeromq \
 && adduser -D -H -u 10001 gotrain

COPY --from=builder /out/gotrain-bridge /usr/local/bin/gotrain-bridge

USER gotrain
ENTRYPOINT ["gotrain-bridge"]

FROM alpine:3

# Only the ZeroMQ runtime library is needed; ca-certificates for reporting to Sentry over HTTPS
RUN apk add --no-cache zeromq ca-certificates \
 && adduser -D -H -u 10001 gotrain \
 && mkdir /data && chown gotrain:gotrain /data

COPY --from=builder /out/gotrain /usr/local/bin/gotrain
# Default line colours; mount another file over it (or set LINES_PRESENTATION_FILE) to override
COPY config/line_presentation.example.csv /etc/gotrain/line_presentation.csv

USER gotrain
ENV API_ADDRESS=:8080 \
    STORES_LOCATION=/data/ \
    LINES_PRESENTATION_FILE=/etc/gotrain/line_presentation.csv
VOLUME /data
EXPOSE 8080
ENTRYPOINT ["gotrain"]
CMD ["server"]
