FROM golang:1.26-alpine AS builder

WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download github.com/coder/websocket golang.org/x/sys golang.org/x/time
COPY cmd/browser-gateway ./cmd/browser-gateway
COPY src/gateway ./src/gateway

RUN CGO_ENABLED=0 go build -trimpath -ldflags "-s -w" -o /bin/browser-gateway ./cmd/browser-gateway

FROM alpine:3.22

COPY --from=builder /bin/browser-gateway /bin/browser-gateway
USER 65532:65532

# Leaves a 128 MiB container room for the kernel's socket buffers, which count against it too.
ENV GOMEMLIMIT=64MiB

EXPOSE 8080
ENTRYPOINT ["/bin/browser-gateway"]