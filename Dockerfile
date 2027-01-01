# syntax=docker/dockerfile:1
FROM --platform=$BUILDPLATFORM node:24.24.0-trixie-slim AS web
WORKDIR /src/web
COPY web/package.json web/package-lock.json ./
RUN npm ci
COPY web/ ./
RUN npm run build

FROM --platform=$BUILDPLATFORM golang:1.27.5-trixie AS build
ARG TARGETOS TARGETARCH
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
COPY --from=web /src/internal/webui/dist internal/webui/dist
ARG VERSION=dev
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build -tags webui -trimpath \
    -ldflags="-s -w -X github.com/nachrivcost/cloudminati/agent.Version=$VERSION" -o /out/ ./cmd/...

FROM gcr.io/distroless/static-debian13:nonroot AS server
COPY --from=build /out/cloudminati /cloudminati
EXPOSE 8080 8081 9464
ENTRYPOINT ["/cloudminati"]
CMD ["server"]

# The agent runs as UID 65532 with CAP_DAC_READ_SEARCH permitted on the binary and raises it at start;
# BuildKit keeps the xattr.
FROM build AS agent-caps
RUN apt-get update -qq && apt-get install -y -qq --no-install-recommends libcap2-bin >/dev/null \
    && setcap cap_dac_read_search+p /out/cloudminati-agent

FROM gcr.io/distroless/static-debian13:nonroot AS agent
COPY --from=agent-caps /out/cloudminati-agent /cloudminati-agent
ENTRYPOINT ["/cloudminati-agent"]
