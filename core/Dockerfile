FROM golang:1.24-alpine AS build

WORKDIR /src
COPY go.mod ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/stone-market-api ./cmd/server

FROM alpine:3.22
RUN apk add --no-cache ca-certificates && addgroup -S app && adduser -S -G app app
WORKDIR /app
COPY --from=build /out/stone-market-api ./stone-market-api
RUN mkdir -p /data/uploads && chown -R app:app /data
USER app
EXPOSE 8080
ENTRYPOINT ["./stone-market-api"]