# Image holding mayfly, the reaper, setwebhook and bench (decision 015). Compose picks the command.
# Go cross-compiles on the build platform, so multi-arch builds need no CPU emulation.
FROM --platform=$BUILDPLATFORM golang:1.23-bookworm AS build
ARG TARGETOS TARGETARCH
ARG VERSION=dev
WORKDIR /src
COPY go.mod go.sum* ./
RUN go mod download
COPY cmd ./cmd
COPY internal ./internal
RUN for cmd in mayfly reaper setwebhook bench; do \
		CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build -trimpath \
			-ldflags "-s -w -X main.version=$VERSION" -o /out/$cmd ./cmd/$cmd; \
	done
# A new volume copies this mode, so whatever UID Compose picks can write the learned list (decision 036).
RUN mkdir -p /state/var/lib/mayfly && chmod 1777 /state/var/lib/mayfly

FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /out/ /usr/local/bin/
COPY --from=build /state/ /
USER nonroot:nonroot
# 8080 is the webhook; 8081 the ops endpoints, for the Compose network only (decision 018). EXPOSE publishes nothing.
EXPOSE 8080 8081
ENTRYPOINT ["/usr/local/bin/mayfly"]
