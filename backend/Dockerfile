# syntax=docker/dockerfile:1
# The production backend image: `statusly serve` by default, and the agent
# with `agent run`. Builds for linux/amd64 and linux/arm64 (agents run on ARM
# hosts too): the build stage runs on the builder's own platform and Go
# cross-compiles, so an arm64 image needs no emulation.
#
#   docker build -t statusly-backend --build-arg VERSION=v1.2.3 backend
#   docker buildx build --platform linux/amd64,linux/arm64 backend

FROM --platform=$BUILDPLATFORM golang:1.26-bookworm AS build
ARG TARGETOS TARGETARCH
ARG VERSION=dev
WORKDIR /src
COPY go.mod go.sum ./
RUN --mount=type=cache,target=/go/pkg/mod go mod download
COPY . .
RUN --mount=type=cache,target=/go/pkg/mod --mount=type=cache,target=/root/.cache/go-build \
	CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH \
	go build -trimpath -ldflags "-s -w -X main.version=${VERSION}" -o /out/statusly ./cmd/statusly
# The agent's state directory, owned by the nonroot user: a new named volume
# mounted there takes this owner and mode, so the agent can write to it.
RUN mkdir /out/agent-state
# Where an export uploaded in the setup wizard waits until it is restored
# (STATUSLY_TRANSFER_DIR); the transfer volume is mounted there.
RUN mkdir /out/transfer
# Where scheduled exports are written (STATUSLY_EXPORT_DIR); the production
# stack mounts BACKUP_DIR/exports there.
RUN mkdir /out/exports
# Where serve reaches the built-in agent's state directory
# (STATUSLY_BUILTIN_AGENT_DIR): the production stack mounts the agent's
# volume there as well as at the agent's own state directory.
RUN mkdir /out/builtin-agent

# Distroless: CA certificates and tzdata, no shell. Runs as nonroot (65532);
# the binary belongs to root, so the app can't change its own code.
FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /out/statusly /usr/local/bin/statusly
COPY --from=build --chown=65532:65532 --chmod=0700 /out/agent-state /var/lib/statusly-agent
COPY --from=build --chown=65532:65532 --chmod=0700 /out/transfer /var/lib/statusly/transfer
COPY --from=build --chown=65532:65532 --chmod=0700 /out/exports /var/lib/statusly/exports
COPY --from=build --chown=65532:65532 --chmod=0700 /out/builtin-agent /var/lib/statusly/builtin-agent
EXPOSE 8080
ENTRYPOINT ["statusly"]
CMD ["serve"]
# For serve. An agent container overrides it with `statusly agent
# healthcheck` (see deploy/agent/compose.yml).
HEALTHCHECK --interval=30s --timeout=5s --start-period=30s --retries=3 CMD ["statusly", "healthcheck"]
