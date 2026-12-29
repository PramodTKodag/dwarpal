# syntax=docker/dockerfile:1
# One image for local runs, CI and release (shared contracts, "Docker").

FROM --platform=$BUILDPLATFORM golang:1.27@sha256:3e9fdd830830e9c6005d172aefd8a14aa1fd193c9975c6cb244b7810173f6d1a AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
# Cross-compile on the build platform; never emulate the target.
ARG TARGETOS
ARG TARGETARCH
# DATE is RFC 3339 UTC, e.g. 2026-12-08T10:00:00Z.
ARG VERSION=dev
ARG COMMIT=
ARG DATE=
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build -trimpath \
      -ldflags "-s -w -X main.version=${VERSION} -X main.commit=${COMMIT} -X main.date=${DATE}" \
      -o /out/dwarpal ./cmd/dwarpal \
 && mkdir -p /out/data \
 && chmod 0700 /out/data

FROM gcr.io/distroless/static-debian13:nonroot@sha256:8ce6dd87e9823c5b48dcfb2c8604714ccb351ce59607327bcc4957448da279b5
COPY --from=build /out/dwarpal /dwarpal
COPY --from=build --chown=65532:65532 --chmod=0700 /out/data /var/lib/dwarpal
ENV DWARPAL_CONFIG=/etc/dwarpal/dwarpal.yaml
USER nonroot
EXPOSE 4318
VOLUME /var/lib/dwarpal
ENTRYPOINT ["/dwarpal"]
CMD ["serve"]
