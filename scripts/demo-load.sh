#!/bin/sh
# Carga de demonstração do FIAP X (também: make demo N=...).
#
# Cadastra o usuário de demo (ou faz login se ele já existir), envia N vídeos
# em paralelo (mistura de ok-5s.mp4 e ok-12s.mp4 com 1 corrompido.mp4) e
# acompanha os status até todos finalizarem, mostrando um resumo no fim.
# Durante a execução, veja o dashboard em http://localhost:3000.
#
# Só precisa de sh e curl. Usa jq se estiver instalado; senão, sed.
#
# Variáveis (opcionais):
#   N=10                       quantidade de vídeos
#   API=http://localhost:8080  endereço da api
#   EMAIL=demo@example.com     usuário da demo
#   PASSWORD=demo-fiapx-123    senha do usuário da demo
#   SAMPLES=samples            pasta dos vídeos de teste (make samples)
#   TIMEOUT=300                segundos para esperar o processamento
set -eu

N=${N:-10}
API=${API:-http://localhost:8080}
EMAIL=${EMAIL:-demo@example.com}
PASSWORD=${PASSWORD:-demo-fiapx-123}
SAMPLES=${SAMPLES:-samples}
TIMEOUT=${TIMEOUT:-300}

die() {
	echo "erro: $*" >&2
	exit 1
}

command -v curl >/dev/null 2>&1 || die "curl não encontrado"
case $N in '' | *[!0-9]*) die "N deve ser um número inteiro: $N" ;; esac
[ "$N" -ge 1 ] || die "N deve ser maior que zero"
for f in ok-5s.mp4 ok-12s.mp4 corrompido.mp4; do
	[ -f "$SAMPLES/$f" ] || die "$SAMPLES/$f não existe; rode antes: make samples"
done

if command -v jq >/dev/null 2>&1; then
	HAS_JQ=1
else
	HAS_JQ=0
fi

# json_get CAMPO: lê um JSON de um nível na entrada e imprime o valor do campo
# (texto ou número). Sem jq, usa sed: suficiente para as respostas da api.
json_get() {
	if [ "$HAS_JQ" = 1 ]; then
		jq -r --arg k "$1" '.[$k] // empty'
	else
		sed -n "s/.*\"$1\":\"\([^\"]*\)\".*/\1/p; t; s/.*\"$1\":\([0-9][0-9]*\).*/\1/p" | head -n 1
	fi
}

TMP=$(mktemp -d)
trap 'rm -rf "$TMP"' EXIT INT TERM

# --- usuário ------------------------------------------------------------------
# As chamadas decidem pelo status HTTP (-w %{http_code}), não pelo exit do curl:
# assim um exit diferente de zero com a resposta já recebida não derruba o
# script por causa do set -e.
creds=$(printf '{"email":"%s","password":"%s"}' "$EMAIL" "$PASSWORD")
code=$(curl -s -o "$TMP/register" -w '%{http_code}' -X POST "$API/auth/register" \
	-H 'Content-Type: application/json' -d "$creds" || true)
# Sem resposta HTTP (000 ou vazio): api fora do ar.
case $code in '' | 000) die "api fora do ar em $API (rode: make up)" ;; esac
case $code in
201) echo "usuário $EMAIL cadastrado" ;;
409) echo "usuário $EMAIL já existe; fazendo login" ;;
*) die "cadastro falhou (HTTP $code): $(cat "$TMP/register")" ;;
esac

code=$(curl -s -o "$TMP/login" -w '%{http_code}' -X POST "$API/auth/login" \
	-H 'Content-Type: application/json' -d "$creds" || true)
[ "$code" = 200 ] || die "login falhou (HTTP $code): $(cat "$TMP/login")"
TOKEN=$(json_get access_token <"$TMP/login")
[ -n "$TOKEN" ] || die "token ausente na resposta do login"

# --- uploads em paralelo ------------------------------------------------------
# O corrompido vai no meio do lote; os demais alternam entre 5s e 12s.
bad=$(((N + 1) / 2))
echo "enviando $N vídeos em paralelo para $API ..."
start=$(date +%s)
i=1
while [ "$i" -le "$N" ]; do
	if [ "$i" -eq "$bad" ]; then
		file=corrompido.mp4
	elif [ $((i % 2)) -eq 0 ]; then
		file=ok-12s.mp4
	else
		file=ok-5s.mp4
	fi
	echo "$file" >"$TMP/name.$i"
	curl -s -o "$TMP/up.$i" -w '%{http_code}' -X POST "$API/videos" \
		-H "Authorization: Bearer $TOKEN" -F "video=@$SAMPLES/$file" >"$TMP/code.$i" &
	i=$((i + 1))
done
wait

accepted=0
i=1
while [ "$i" -le "$N" ]; do
	code=$(cat "$TMP/code.$i")
	if [ "$code" = 202 ]; then
		json_get id <"$TMP/up.$i" >"$TMP/id.$i"
		accepted=$((accepted + 1))
	else
		echo "  upload $i ($(cat "$TMP/name.$i")) falhou: HTTP $code $(cat "$TMP/up.$i")"
		: >"$TMP/id.$i"
	fi
	i=$((i + 1))
done
echo "$accepted de $N uploads aceitos (HTTP 202) em $(($(date +%s) - start))s"
[ "$accepted" -gt 0 ] || die "nenhum upload aceito"

# --- acompanhamento -----------------------------------------------------------
echo "acompanhando o processamento (dashboard: http://localhost:3000) ..."
last=""
while :; do
	pend=0 proc=0 done_ok=0 done_err=0
	i=1
	while [ "$i" -le "$N" ]; do
		id=$(cat "$TMP/id.$i")
		if [ -n "$id" ]; then
			curl -s "$API/videos/$id" -H "Authorization: Bearer $TOKEN" >"$TMP/st.$i" || : >"$TMP/st.$i"
			case $(json_get status <"$TMP/st.$i") in
			CONCLUIDO) done_ok=$((done_ok + 1)) ;;
			ERRO) done_err=$((done_err + 1)) ;;
			PROCESSANDO) proc=$((proc + 1)) ;;
			*) pend=$((pend + 1)) ;;
			esac
		fi
		i=$((i + 1))
	done
	now="PENDENTE=$pend PROCESSANDO=$proc CONCLUIDO=$done_ok ERRO=$done_err"
	if [ "$now" != "$last" ]; then
		echo "  [$(($(date +%s) - start))s] $now"
		last=$now
	fi
	[ $((pend + proc)) -eq 0 ] && break
	if [ $(($(date +%s) - start)) -ge "$TIMEOUT" ]; then
		echo "tempo limite de ${TIMEOUT}s atingido; ainda há vídeos em andamento"
		break
	fi
	sleep 1
done

# --- resumo -------------------------------------------------------------------
echo
echo "resumo ($(($(date +%s) - start))s no total):"
printf '  %-15s %-11s %6s  %s\n' ARQUIVO STATUS FRAMES ID
i=1
while [ "$i" -le "$N" ]; do
	id=$(cat "$TMP/id.$i")
	if [ -n "$id" ]; then
		st=$(json_get status <"$TMP/st.$i")
		frames=$(json_get frame_count <"$TMP/st.$i")
		printf '  %-15s %-11s %6s  %s\n' "$(cat "$TMP/name.$i")" "$st" "${frames:-0}" "$id"
		if [ "$st" = ERRO ]; then
			printf '  %15s motivo: %s\n' "" "$(json_get error <"$TMP/st.$i")"
		fi
	fi
	i=$((i + 1))
done
echo "  total: $accepted enviados, $done_ok concluídos, $done_err com erro"
echo "  e-mails de erro: http://localhost:8025 | dashboard: http://localhost:3000"
