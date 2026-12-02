FROM golang:1.26.1-alpine AS build
WORKDIR /src
COPY go.mod *.go index.html ./
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /xd-network .

FROM scratch
COPY --from=build /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/ca-certificates.crt
COPY --from=build /xd-network /xd-network
ENTRYPOINT ["/xd-network", "-data", "/data"]
