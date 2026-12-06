FROM golang:1.26-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -trimpath -o /clynos ./cmd/clynos
FROM alpine:3.23
RUN addgroup -g 10001 clynos && adduser -D -u 10001 -G clynos clynos && mkdir /data && chown clynos:clynos /data
COPY --from=build /clynos /usr/local/bin/clynos
USER clynos
EXPOSE 2222
ENTRYPOINT ["clynos", "-host-key", "/data/ssh_host_ed25519_key", "-startup-config", "/data/startup-config.cfg"]
