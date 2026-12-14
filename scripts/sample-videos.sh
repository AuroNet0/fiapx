#!/usr/bin/env sh
# Gera vídeos de teste em samples/ usando a imagem do worker (que tem ffmpeg),
# sem precisar de ffmpeg instalado na máquina.
#
#   ok-5s.mp4        vídeo sintético de 5 s (testsrc)     -> processa com sucesso
#   ok-12s.mp4       vídeo sintético de 12 s              -> processa com sucesso
#   corrompido.mp4   ok-12s.mp4 truncado pela metade      -> passa no upload
#                    (magic bytes de MP4), mas o ffmpeg falha: demonstra o
#                    status ERRO e a notificação por e-mail
#   nao-e-video.mp4  arquivo de texto renomeado            -> recusado no upload (400)
set -eu

ROOT=$(cd "$(dirname "$0")/.." && pwd)
OUT="$ROOT/samples"
IMAGE=${WORKER_IMAGE:-fiapx-worker:local}

mkdir -p "$OUT"

if ! docker image inspect "$IMAGE" >/dev/null 2>&1; then
  echo "Imagem $IMAGE não encontrada; construindo o worker..."
  docker compose -f "$ROOT/deploy/docker-compose.yml" build worker
fi

# No Git Bash (Windows) o Docker precisa do caminho no formato C:/...
HOST_OUT=$(cd "$OUT" && (pwd -W 2>/dev/null || pwd))
export MSYS_NO_PATHCONV=1

docker run --rm --user "$(id -u):$(id -g)" --entrypoint sh -v "$HOST_OUT:/out" "$IMAGE" -c '
set -eu
cd /out
gen() {
  ffmpeg -nostdin -hide_banner -loglevel error -y \
    -f lavfi -i "testsrc=duration=$1:size=640x360:rate=25" -pix_fmt yuv420p "$2"
}
gen 5 ok-5s.mp4
gen 12 ok-12s.mp4

size=$(wc -c < ok-12s.mp4)
head -c $((size / 2)) ok-12s.mp4 > corrompido.mp4
if ffmpeg -nostdin -loglevel error -i corrompido.mp4 -f null - 2>/dev/null; then
  echo "AVISO: corrompido.mp4 ainda é legível pelo ffmpeg" >&2
  exit 1
fi

printf "Este arquivo é texto puro, não é um vídeo.\n" > nao-e-video.mp4
ls -l /out
'
echo "Vídeos de teste gerados em $OUT"
