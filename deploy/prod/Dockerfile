# Imagem de produção: binário já compilado (GOOS=linux) + ffmpeg para converter áudios.
FROM alpine:3.21
RUN apk add --no-cache ca-certificates ffmpeg tzdata && mkdir -p /data/nats && chown 65534:65534 /data/nats
ENV TZ=America/Sao_Paulo
COPY wosch-wa /usr/local/bin/wosch-wa
USER 65534
EXPOSE 8080
ENTRYPOINT ["/usr/local/bin/wosch-wa"]
