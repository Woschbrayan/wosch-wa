FROM golang:1.27-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/wosch-wa ./cmd/server

FROM alpine:3.21
RUN apk add --no-cache ca-certificates ffmpeg tzdata
COPY --from=build /out/wosch-wa /usr/local/bin/wosch-wa
USER 65534
ENTRYPOINT ["/usr/local/bin/wosch-wa"]
