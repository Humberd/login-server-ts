FROM golang:1.26-alpine AS builder

WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download github.com/coder/websocket golang.org/x/sys golang.org/x/time
COPY cmd/game-gateway ./cmd/game-gateway
COPY src/gateway ./src/gateway

RUN CGO_ENABLED=0 go build -trimpath -ldflags "-s -w" -o /bin/game-gateway ./cmd/game-gateway

FROM alpine:3.22

COPY --from=builder /bin/game-gateway /bin/game-gateway
USER 65532:65532

# Leaves a 128 MiB container room for the kernel's socket buffers, which count against it too.
ENV GOMEMLIMIT=64MiB

EXPOSE 8080
ENTRYPOINT ["/bin/game-gateway"]