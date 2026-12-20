# Build stage: compile a static binary.
FROM golang:1.23-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
ARG VERSION=dev
RUN CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -X main.version=${VERSION}" -o /firmware-hub .

# Runtime stage: distroless, no shell, runs as non-root (uid 65532). Image is ~15 MB.
FROM gcr.io/distroless/static-debian12:nonroot
LABEL org.opencontainers.image.source="https://github.com/nongtanxd/Shipyard-SLOs"
COPY --from=build /firmware-hub /firmware-hub
EXPOSE 8080
USER nonroot:nonroot
ENTRYPOINT ["/firmware-hub"]
