FROM golang:1.27-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/docflow ./cmd/docflow

FROM alpine:3.25
RUN apk add --no-cache ca-certificates tzdata \
    && adduser -D -u 10001 docflow \
    && mkdir -p /data && chown docflow /data
COPY --from=build /out/docflow /usr/local/bin/docflow
USER docflow
ENV STORAGE_DIR=/data
EXPOSE 8080
ENTRYPOINT ["docflow"]
CMD ["api"]
