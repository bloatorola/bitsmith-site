FROM golang:1.26-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
ENV CGO_ENABLED=0
RUN go build -p 1 -trimpath -ldflags="-s -w" -o /out/bitsmith ./cmd/bitsmith

FROM alpine:3.21
RUN apk add --no-cache ca-certificates tzdata su-exec \
  && adduser -D -H -u 65532 app
COPY --from=build /out/bitsmith /usr/local/bin/bitsmith
COPY docker/entrypoint.sh /entrypoint.sh
RUN chmod 755 /entrypoint.sh \
  && mkdir -p /data \
  && chown app:app /data
VOLUME /data
EXPOSE 8080
ENV PORT=8080 \
    DATA_DIR=/data
ENTRYPOINT ["/entrypoint.sh"]
