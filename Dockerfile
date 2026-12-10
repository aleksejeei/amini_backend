FROM golang:1.27.4-alpine3.24 AS build

WORKDIR /src

COPY go.mod go.sum ./
RUN go mod download

COPY cmd ./cmd
COPY internal ./internal

RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/amini-server ./cmd/app

FROM alpine:3.24.4

RUN apk add --no-cache ca-certificates \
    && addgroup -g 10001 -S amini \
    && adduser -S -D -H -u 10001 -G amini amini \
    && mkdir -p /data/files \
    && chown -R amini:amini /data

WORKDIR /app

COPY --from=build /out/amini-server /usr/local/bin/amini-server

USER amini:amini
EXPOSE 8000

ENTRYPOINT ["/usr/local/bin/amini-server"]
