#!/usr/bin/env bash
# Runs ON THE SERVER, installed in /root/deploy-wosch/wosch-wa/, outside the repository, so a merge cannot replace it.
# It is the only command the GitHub key can run. It always publishes main; changes here need a new install by hand.
set -euo pipefail
PROJECT=/root/projects/wosch-wa
BASE=/root/deploy-wosch/wosch-wa
exec 9>"$BASE/lock"
flock -w 1200 9 || { echo "Another deploy is still running."; exit 1; }

export GIT_SSH_COMMAND="ssh -i $BASE/github_read -o IdentitiesOnly=yes -o StrictHostKeyChecking=yes -o UserKnownHostsFile=$BASE/known_hosts_github"
cd "$BASE/repo"
git fetch --quiet origin main
git checkout --quiet --force --detach origin/main
git clean -fdxq
echo "Publishing $(git log -1 --format='%h %s')"

healthy() {
  for _ in $(seq 1 45); do
    curl -fsS -m 3 -o /dev/null http://127.0.0.1:3050/healthz 2>/dev/null && return 0
    sleep 2
  done
  return 1
}

# Built in a container; a failed build leaves the running version alone.
docker run --rm -v "$BASE/repo:/src" -v wosch-wa-go:/go -v wosch-wa-go-build:/root/.cache/go-build -w /src -e CGO_ENABLED=0 \
  golang:1.27-alpine go build -buildvcs=false -trimpath -ldflags="-s -w" -o deploy/prod/wosch-wa ./cmd/server

# Database copy before every deploy; the last 5 are kept.
mkdir -p "$BASE/backups"
copy="$BASE/backups/auto-$(date +%Y%m%d-%H%M%S).sql.gz"
(umask 077; docker exec wosch-wa-postgres pg_dump -U wosch wosch_wa </dev/null | gzip > "$copy")
gzip -t "$copy"
find "$BASE/backups" -name 'auto-*.sql.gz' | sort -r | tail -n +6 | xargs -r rm --

FILES=(wosch-wa Dockerfile docker-compose.yml)
apply() {
  (cd "$1" && cp "${FILES[@]}" "$PROJECT/") && cd "$PROJECT" && docker compose up -d --build app </dev/null && sleep 3 && healthy
}
mkdir -p "$BASE/previous"
(cd "$PROJECT" && cp "${FILES[@]}" "$BASE/previous/")
if apply "$BASE/repo/deploy/prod"; then
  docker image prune -f >/dev/null
  echo "Published."
  exit 0
fi
echo "The new version did not answer. Restoring the previous one."
apply "$BASE/previous" && echo "Previous version restored. The database stays as it is." || echo "WARNING: the previous version did not answer either."
exit 1
