# syntax=docker/dockerfile:1

FROM golang:1.27-alpine AS build

WORKDIR /src

# Dependencies first so a code change does not re-download them.
COPY go.mod go.sum ./
RUN go mod download

COPY . .

ARG VERSION=dev
RUN CGO_ENABLED=0 go build \
	-trimpath \
	-ldflags "-s -w -X main.version=${VERSION}" \
	-o /out/shirase ./cmd/shirase

FROM alpine:3.24

RUN apk add --no-cache ca-certificates tzdata \
	&& adduser -D -u 10001 -h /state shirase

COPY --from=build /out/shirase /usr/local/bin/shirase

USER 10001:10001
WORKDIR /state

VOLUME ["/state"]

ENTRYPOINT ["shirase"]
CMD ["run"]
