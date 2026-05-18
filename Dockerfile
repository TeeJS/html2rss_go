# syntax=docker/dockerfile:1
FROM golang:1.25-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 GOOS=linux go build -ldflags="-s -w" -o /out/html2rss ./cmd/html2rss

FROM gcr.io/distroless/static:nonroot
COPY --from=build /out/html2rss /html2rss
USER nonroot:nonroot
EXPOSE 8180
ENV HTML2RSS_DATA_DIR=/data HTML2RSS_ADDR=:8180
VOLUME ["/data"]
ENTRYPOINT ["/html2rss"]
