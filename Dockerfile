FROM --platform=$BUILDPLATFORM node:24-alpine AS ui

WORKDIR /ui
COPY ui/package.json ui/package-lock.json ./
RUN npm ci
COPY ui ./
RUN npm run build

FROM --platform=$BUILDPLATFORM golang:1.26-alpine AS builder

WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
COPY --from=ui /ui/dist ./ui/dist
ARG VERSION=dev TARGETOS TARGETARCH
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build -trimpath -ldflags "-s -w -X main.version=$VERSION" -o mocker .

FROM alpine:3.22

RUN apk add --no-cache tzdata
WORKDIR /app
COPY --from=builder /src/mocker /usr/local/bin/mocker
COPY LICENSE THIRD_PARTY_LICENSES /usr/share/doc/mocker/

ENV ADDR=:8080 MOCKER_DATA=/app/data
VOLUME /app/data
EXPOSE 8080
HEALTHCHECK --interval=30s --timeout=3s CMD wget -qO /dev/null http://127.0.0.1:8080/_mocker/api/auth/status || exit 1

ENTRYPOINT ["mocker"]
