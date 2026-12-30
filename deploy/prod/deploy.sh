#!/bin/sh
# Atualiza o Wosch WA no servidor: compila para Linux, envia o binário e reinicia só o app.
# Uso (na pasta wosch-wa):  sh deploy/prod/deploy.sh
set -e
SERVER=root@76.13.172.186
DIR=/root/projects/wosch-wa

echo "1/3 compilando para Linux..."
GOOS=linux GOARCH=amd64 CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o deploy/prod/wosch-wa ./cmd/server

echo "2/3 enviando..."
scp -q deploy/prod/wosch-wa deploy/prod/Dockerfile deploy/prod/docker-compose.yml "$SERVER:$DIR/"

echo "3/3 reiniciando o app (o banco não é tocado)..."
ssh "$SERVER" "cd $DIR && docker compose up -d --build app && sleep 5 && curl -fsS 127.0.0.1:3050/healthz"
echo
echo "pronto: https://wa.76-13-172-186.sslip.io"
