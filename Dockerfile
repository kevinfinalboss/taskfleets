# The web UI, built once on the build platform
FROM --platform=$BUILDPLATFORM node:26-alpine AS ui
WORKDIR /web
COPY web/package.json web/package-lock.json ./
RUN npm ci --no-fund --no-audit
COPY web/ ./
RUN mkdir -p ../internal/web/dist && npm run build

# The taskfleets binary, with the UI embedded
FROM --platform=$BUILDPLATFORM golang:1.27 AS builder
ARG TARGETOS
ARG TARGETARCH
WORKDIR /workspace
COPY go.mod go.sum ./
RUN go mod download
COPY . .
COPY --from=ui /internal/web/dist ./internal/web/dist
RUN CGO_ENABLED=0 GOOS=${TARGETOS:-linux} GOARCH=${TARGETARCH} go build -trimpath -ldflags="-s -w" -o taskfleets cmd/main.go

FROM gcr.io/distroless/static:nonroot
WORKDIR /
COPY --from=builder /workspace/taskfleets .
USER 65532:65532
ENTRYPOINT ["/taskfleets"]
