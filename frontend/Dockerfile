FROM golang:1.27-alpine AS build
WORKDIR /src
COPY . .
RUN --mount=type=cache,target=/root/.cache/go-build \
    CGO_ENABLED=0 go build -o /bin/frontend ./cmd/frontend

FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /bin/frontend /frontend
ENTRYPOINT ["/frontend"]
