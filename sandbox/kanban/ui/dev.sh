#!/bin/sh
# Starts the database, the generated app and this UI. Ctrl-C stops them.
set -e
cd "$(dirname "$0")"
db=vof-kanban-db
docker start $db >/dev/null 2>&1 ||
  docker run -d --name $db -e POSTGRES_PASSWORD=pw -p 127.0.0.1:55432:5432 postgres:17-alpine >/dev/null
until docker exec $db pg_isready -h 127.0.0.1 -U postgres >/dev/null 2>&1; do sleep 0.5; done

"$HOME/go/bin/voc" build ..
export DATABASE_URL="postgres://postgres:pw@127.0.0.1:55432/postgres?sslmode=disable" ADDR=localhost:18080
( cd .. && go mod tidy && go build -o bin/app ./cmd/app && ./bin/app migrate )
../bin/app &
app=$!
trap 'kill $app; docker stop '$db' >/dev/null' EXIT

[ -d node_modules ] || npm install
npm run dev
