FROM --platform=$BUILDPLATFORM golang:1.26-alpine AS builder
ARG TARGETOS
ARG TARGETARCH
WORKDIR /app
COPY go.mod go.sum ./
COPY cmd/ cmd/
COPY config/ config/
COPY internal/ internal/
COPY pkg/ pkg/
RUN CGO_ENABLED=0 GOOS=${TARGETOS} GOARCH=${TARGETARCH} go build -o /app/fsb -ldflags="-w -s" ./cmd/fsb

FROM alpine:3.24
RUN apk add --no-cache ffmpeg ca-certificates tzdata
RUN adduser -D -u 1000 hfuser \
    && mkdir -p /app /tmp \
    && chown -R hfuser:hfuser /app /tmp

WORKDIR /app
COPY --from=builder --chown=hfuser:hfuser /app/fsb /app/fsb

USER 1000
ENV PORT=7860
ENV TRANSCODE_ENABLED=true
ENV TRANSCODE_HEIGHT=480
EXPOSE 7860
ENTRYPOINT ["/app/fsb", "run"]
