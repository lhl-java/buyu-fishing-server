FROM golang:1.24-alpine AS builder
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" -o /out/buyu_fishing ./cmd/buyu_fishing

FROM alpine:3.21
RUN apk add --no-cache ca-certificates tzdata
COPY --from=builder /out/buyu_fishing /usr/local/bin/buyu_fishing
EXPOSE 8081 19100 19101
ENTRYPOINT ["/usr/local/bin/buyu_fishing"]
