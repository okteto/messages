FROM golang:1.27-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN --mount=type=cache,target=/go/pkg/mod go mod download
COPY . .
RUN --mount=type=cache,target=/go/pkg/mod --mount=type=cache,target=/root/.cache/go-build \
    CGO_ENABLED=0 go build -o /bin/messages ./cmd/messages

FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /bin/messages /messages
ENTRYPOINT ["/messages"]
