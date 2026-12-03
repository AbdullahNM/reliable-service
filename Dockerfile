FROM --platform=$BUILDPLATFORM golang:1.26.11-alpine3.24@sha256:ecb67f987aa1a57794c91d19ade7ae0209f2f0f5496aaef9e6ae85ddf92d02ab AS build
ARG TARGETOS
ARG TARGETARCH
WORKDIR /src
COPY go.mod ./
COPY cmd ./cmd
COPY internal ./internal
RUN GOOS=$TARGETOS GOARCH=$TARGETARCH CGO_ENABLED=0 go build -trimpath -o /service ./cmd/service

# Explicitly selected by the local crash verification only.
FROM busybox:1.37.0-musl@sha256:f6a95d611e0a8780fabdb2aec43e31275b2720dfefa3e41b16835bfc42454478 AS crash-fixture
COPY --from=build /service /service
COPY scripts/crash-once.sh /crash-once.sh
USER 65532:65532
ENTRYPOINT ["/bin/sh", "/crash-once.sh"]

FROM scratch AS runtime
COPY --from=build /service /service
ARG VERSION=local
ENV VERSION=${VERSION}
USER 65532:65532
EXPOSE 8080
ENTRYPOINT ["/service"]
