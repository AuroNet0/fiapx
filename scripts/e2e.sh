#!/bin/sh
# Teste ponta a ponta do FIAP X contra o ambiente do compose (também: make e2e).
# Pré-requisitos: make up e make samples. Sai com 1 se qualquer verificação
# falhar, mostrando todas as falhas encontradas.
#
# Variáveis (opcionais):
#   API=http://localhost:8080       endereço da api
#   MAILPIT=http://localhost:8025   endereço do Mailpit
#   SAMPLES=samples                 vídeos de teste (make samples)
#   TIMEOUT=180                     segundos para esperar o processamento
set -eu

# shellcheck source=scripts/lib.sh
. "$(dirname "$0")/lib.sh"

MAILPIT=${MAILPIT:-http://localhost:8025}
SAMPLES=${SAMPLES:-samples}
TIMEOUT=${TIMEOUT:-180}
PASSWORD=e2e-senha-forte-123
EXPECTED_SUBJECT="FIAP X: não foi possível processar o vídeo corrompido.mp4"

require_cmd curl
for f in ok-5s.mp4 ok-12s.mp4 corrompido.mp4 nao-e-video.mp4; do
	[ -f "$SAMPLES/$f" ] || die "$SAMPLES/$f não existe; rode antes: make samples"
done

TMP=$(mktemp -d)
trap 'rm -rf "$TMP"' EXIT INT TERM

FAILURES=0
pass() { echo "  ok    $*"; }
fail() {
	echo "  FALHA $*"
	FAILURES=$((FAILURES + 1))
}
# expect DESCRIÇÃO ESPERADO OBTIDO
expect() {
	if [ "$2" = "$3" ]; then pass "$1"; else fail "$1: esperado '$2', obtido '$3'"; fi
}

start=$(date +%s)
suffix=$(random_suffix)
EMAIL_A="e2e-a-$suffix@example.com"
EMAIL_B="e2e-b-$suffix@example.com"

echo "== usuários"
expect "cadastro do usuário A (201)" 201 "$(register "$EMAIL_A" "$PASSWORD" "$TMP/reg")"
expect "cadastro do usuário B (201)" 201 "$(register "$EMAIL_B" "$PASSWORD" "$TMP/reg")"
expect "cadastro repetido é recusado (409)" 409 "$(register "$EMAIL_A" "$PASSWORD" "$TMP/reg")"
TOKEN_A=$(login "$EMAIL_A" "$PASSWORD" "$TMP/login")
TOKEN_B=$(login "$EMAIL_B" "$PASSWORD" "$TMP/login")
pass "login dos dois usuários"

echo "== uploads do usuário A"
for f in ok-5s ok-12s corrompido; do
	code=$(upload "$TOKEN_A" "$SAMPLES/$f.mp4" "$TMP/up.$f")
	expect "upload de $f.mp4 (202)" 202 "$code"
	id=$(json_get id <"$TMP/up.$f")
	[ -n "$id" ] || die "upload de $f.mp4 sem id: $(cat "$TMP/up.$f")"
	echo "$id" >"$TMP/id.$f"
done
expect "upload de nao-e-video.mp4 é recusado (400)" 400 "$(upload "$TOKEN_A" "$SAMPLES/nao-e-video.mp4" "$TMP/up.bad")"
expect "upload sem token é recusado (401)" 401 "$(http "$TMP/x" POST "$API/videos" -F "video=@$SAMPLES/ok-5s.mp4")"

echo "== processamento (timeout ${TIMEOUT}s)"
while :; do
	pending=0
	for f in ok-5s ok-12s corrompido; do
		st=$(video_status "$TOKEN_A" "$(cat "$TMP/id.$f")" "$TMP/st.$f")
		echo "$st" >"$TMP/status.$f"
		case $st in CONCLUIDO | ERRO) ;; *) pending=$((pending + 1)) ;; esac
	done
	[ "$pending" -eq 0 ] && break
	if [ $(($(date +%s) - start)) -ge "$TIMEOUT" ]; then
		fail "processamento não terminou em ${TIMEOUT}s"
		break
	fi
	sleep 1
done
expect "ok-5s.mp4 CONCLUIDO" CONCLUIDO "$(cat "$TMP/status.ok-5s")"
expect "ok-12s.mp4 CONCLUIDO" CONCLUIDO "$(cat "$TMP/status.ok-12s")"
expect "corrompido.mp4 em ERRO" ERRO "$(cat "$TMP/status.corrompido")"
expect "frame_count de ok-5s.mp4" 5 "$(json_get frame_count <"$TMP/st.ok-5s")"
expect "frame_count de ok-12s.mp4" 12 "$(json_get frame_count <"$TMP/st.ok-12s")"
case $(json_get error <"$TMP/st.corrompido") in
"Não foi possível processar o vídeo."*) pass "corrompido.mp4 com a mensagem amigável" ;;
*) fail "mensagem de erro do corrompido: $(json_get error <"$TMP/st.corrompido")" ;;
esac

echo "== downloads"
for pair in ok-5s:5 ok-12s:12; do
	f=${pair%%:*} want=${pair#*:}
	code=$(http "$TMP/$f.zip" GET "$API/videos/$(cat "$TMP/id.$f")/download" -H "Authorization: Bearer $TOKEN_A")
	expect "download do ZIP de $f.mp4 (200)" 200 "$code"
	[ "$code" = 200 ] && expect "frames no ZIP de $f.mp4 (unzip -l)" "$want" "$(zip_frames "$TMP/$f.zip")"
done
expect "download do vídeo com erro (409)" 409 \
	"$(http "$TMP/x" GET "$API/videos/$(cat "$TMP/id.corrompido")/download" -H "Authorization: Bearer $TOKEN_A")"

echo "== isolamento entre usuários"
ID_A=$(cat "$TMP/id.ok-5s")
expect "usuário B não vê o vídeo do A (404)" 404 "$(http "$TMP/x" GET "$API/videos/$ID_A" -H "Authorization: Bearer $TOKEN_B")"
expect "usuário B não baixa o ZIP do A (404)" 404 "$(http "$TMP/x" GET "$API/videos/$ID_A/download" -H "Authorization: Bearer $TOKEN_B")"
code=$(http "$TMP/list.b" GET "$API/videos" -H "Authorization: Bearer $TOKEN_B")
expect "listagem do usuário B (200)" 200 "$code"
if grep -q '"items":\[\]' "$TMP/list.b"; then
	pass "listagem do usuário B vazia"
else
	fail "listagem do usuário B deveria ser vazia: $(cat "$TMP/list.b")"
fi

echo "== e-mail de erro no Mailpit"
query="to:\"$EMAIL_A\""
# Codifica só os caracteres que aparecem no e-mail de teste.
encoded=$(printf '%s' "$query" | sed 's/%/%25/g; s/"/%22/g; s/:/%3A/g; s/@/%40/g; s/+/%2B/g')
count=0
deadline=$(($(date +%s) + 60))
while [ "$(date +%s)" -lt "$deadline" ]; do
	code=$(http "$TMP/mail" GET "$MAILPIT/api/v1/search?query=$encoded")
	[ "$code" = 200 ] && count=$(json_get messages_count <"$TMP/mail")
	[ "${count:-0}" -ge 1 ] && break
	sleep 1
done
expect "e-mails para o usuário A" 1 "${count:-0}"
if grep -qF "\"Subject\":\"$EXPECTED_SUBJECT\"" "$TMP/mail"; then
	pass "assunto: $EXPECTED_SUBJECT"
else
	fail "assunto esperado '$EXPECTED_SUBJECT' não encontrado: $(grep -o '"Subject":"[^"]*"' "$TMP/mail" | head -n 3)"
fi
count_b=$(http "$TMP/mail.b" GET "$MAILPIT/api/v1/search?query=$(printf '%s' "to:\"$EMAIL_B\"" | sed 's/"/%22/g; s/:/%3A/g; s/@/%40/g')")
[ "$count_b" = 200 ] && expect "nenhum e-mail para o usuário B" 0 "$(json_get messages_count <"$TMP/mail.b")"

echo
if [ "$FAILURES" -gt 0 ]; then
	echo "e2e: $FAILURES verificação(ões) falharam ($(($(date +%s) - start))s)"
	exit 1
fi
echo "e2e: todas as verificações passaram ($(($(date +%s) - start))s)"
