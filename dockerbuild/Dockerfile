FROM golang:1.27.5-alpine AS build

WORKDIR /go/src/app
COPY . .

RUN --mount=type=cache,target=/go/pkg/mod go build -o /action ./dockerbuild/cmd;

FROM quay.io/buildah/stable:v1.45.1

RUN mkdir -p /etc/containers/registries.conf.d \
    && echo 'short-name-mode = "disabled"' > /etc/containers/registries.conf.d/99-short-name-mode.conf

COPY --from=build /action /action

ENTRYPOINT ["/action"]
