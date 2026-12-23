FROM golang:1.26.1-alpine AS build
WORKDIR /src
RUN apk add --no-cache gcc musl-dev
COPY go.mod go.sum ./
RUN go mod download
COPY src/ ./src/
RUN CGO_ENABLED=1 CGO_CFLAGS="-Os -g0" go build -trimpath -ldflags='-s -w -linkmode external -extldflags "-static"' -o /xd-network ./src

FROM scratch
COPY LICENSE /LICENSE
COPY --from=build /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/ca-certificates.crt
COPY --from=build /xd-network /xd-network
ENTRYPOINT ["/xd-network", "-data", "/data"]
