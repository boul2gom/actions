FROM golang:1.27.5-alpine AS build
WORKDIR /app
COPY go.mod go.sum ./
RUN --mount=type=cache,target=/go/pkg/mod go mod download
COPY . .
RUN --mount=type=cache,target=/go/pkg/mod --mount=type=cache,target=/root/.cache/go-build \
    CGO_ENABLED=0 GOOS=linux go build -ldflags="-s -w" -o /action .

FROM alpine:3.25.1
RUN apk --no-cache add ca-certificates git gnupg
COPY --from=build /action /action
ENTRYPOINT ["/action"]
