FROM golang:1.27.5-alpine AS build

WORKDIR /go/src/app
COPY . .

RUN --mount=type=cache,target=/go/pkg/mod go build -o /action ./forgejopackage/cmd;

FROM alpine:3.24.4

COPY --from=build /action /action

ENTRYPOINT ["/action"]
