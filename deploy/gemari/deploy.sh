#!/usr/bin/env bash
# Dipasang di server sebagai /home/ubuntu/waha-leads-deploy.sh dan dijadikan
# satu-satunya perintah yang boleh dijalankan SSH key deploy (command= di
# authorized_keys). Membaca image (docker save | gzip) dari stdin.
set -euo pipefail
cd /home/ubuntu/waha-leads
exec 9>/tmp/waha-leads-deploy.lock
flock 9

IMG=waha-leads-app
C="docker compose -f docker-compose.gemari.yml"
healthy() {
  for _ in $(seq 20); do
    curl -fsS -m 3 http://127.0.0.1:8120/healthz >/dev/null 2>&1 && return 0
    sleep 1
  done
  return 1
}

docker image tag "$IMG:latest" "$IMG:previous"
gunzip | docker load
$C up -d --no-build

if healthy; then
  echo "OK: backend sehat"
else
  echo "GAGAL: rollback ke image sebelumnya" >&2
  $C logs --tail=30 app >&2 || true
  docker image tag "$IMG:previous" "$IMG:latest"
  $C up -d --no-build
  exit 1
fi
