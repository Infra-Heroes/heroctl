# Build stage. Runs on the machine's own architecture and cross-compiles: under
# emulation the arm64 build alone took over ten minutes.
FROM --platform=$BUILDPLATFORM golang:1.27.5-alpine AS builder

WORKDIR /app
RUN apk add --no-cache make git

COPY go.mod go.sum ./
RUN go mod download

COPY . .
ARG SERVER_URL
ARG AUTH_DOMAIN
ARG CLIENT_ID
ARG VERSION=dev
ENV HERO_SERVER_URL=$SERVER_URL
ENV HERO_AUTH_DOMAIN=$AUTH_DOMAIN
ENV HERO_CLIENT_ID=$CLIENT_ID
ENV HERO_VERSION=$VERSION
ARG TARGETOS
ARG TARGETARCH
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH make build

# Final stage
FROM docker:29.10.2-cli

# Install git, since heroctl deploy uses git rev-parse for image tags
RUN apk add --no-cache git

COPY --from=builder /app/heroctl /usr/local/bin/heroctl

ENTRYPOINT ["/usr/local/bin/heroctl"]
