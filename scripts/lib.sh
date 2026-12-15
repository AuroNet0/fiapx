#!/bin/sh
# Funções comuns dos scripts de demonstração e de teste ponta a ponta.
# Uso: . "$(dirname "$0")/lib.sh"
#
# Só depende de sh e curl. Usa jq se estiver instalado; senão, sed/grep (o
# suficiente para as respostas de um nível da api). Para listar ZIPs usa
# unzip, ou um container alpine se o unzip não existir (Git Bash no Windows).

API=${API:-http://localhost:8080}

# No Git Bash o curl é um executável Windows: com MSYS_NO_PATHCONV=1 (comum ao
# usar docker run) os caminhos /tmp/... deixam de ser convertidos e o curl não
# consegue gravar as respostas. Os scripts não precisam dessa variável.
unset MSYS_NO_PATHCONV

die() {
	echo "erro: $*" >&2
	exit 1
}

require_cmd() {
	for c in "$@"; do
		command -v "$c" >/dev/null 2>&1 || die "$c não encontrado"
	done
}

if command -v jq >/dev/null 2>&1; then
	HAS_JQ=1
else
	HAS_JQ=0
fi

# json_get CAMPO: lê um JSON na entrada e imprime o valor do campo de primeiro
# nível (texto ou número).
json_get() {
	if [ "$HAS_JQ" = 1 ]; then
		jq -r --arg k "$1" '.[$k] // empty'
	else
		sed -n "s/.*\"$1\":\"\([^\"]*\)\".*/\1/p; t; s/.*\"$1\":\([0-9][0-9]*\).*/\1/p" | head -n 1
	fi
}

# http SAIDA METODO URL [args do curl...]: faz a requisição, grava o corpo em
# SAIDA e imprime o status HTTP (000 se não houve resposta). Decide pelo
# status, não pelo exit do curl: um exit diferente de zero com a resposta já
# recebida não derruba os scripts que usam set -e.
http() {
	_out=$1 _method=$2 _url=$3
	shift 3
	curl -s -o "$_out" -w '%{http_code}' -X "$_method" "$_url" "$@" || true
}

# register EMAIL SENHA SAIDA: cadastra e imprime o status (201, 409...).
register() {
	http "$3" POST "$API/auth/register" -H 'Content-Type: application/json' \
		-d "$(printf '{"email":"%s","password":"%s"}' "$1" "$2")"
}

# login EMAIL SENHA SAIDA: faz login e imprime o token; falha se não conseguir.
login() {
	_code=$(http "$3" POST "$API/auth/login" -H 'Content-Type: application/json' \
		-d "$(printf '{"email":"%s","password":"%s"}' "$1" "$2")")
	[ "$_code" = 200 ] || die "login de $1 falhou (HTTP $_code): $(cat "$3")"
	_token=$(json_get access_token <"$3")
	[ -n "$_token" ] || die "token ausente na resposta do login"
	echo "$_token"
}

# upload TOKEN ARQUIVO SAIDA: envia o vídeo e imprime o status (202 esperado).
upload() {
	http "$3" POST "$API/videos" -H "Authorization: Bearer $1" -F "video=@$2"
}

# video_status TOKEN ID SAIDA: grava o JSON do vídeo em SAIDA e imprime o status.
video_status() {
	_code=$(http "$3" GET "$API/videos/$2" -H "Authorization: Bearer $1")
	[ "$_code" = 200 ] || {
		echo "HTTP_$_code"
		return 0
	}
	json_get status <"$3"
}

# zip_frames ARQUIVO: imprime quantos frames (frame_NNNN.png) o ZIP contém.
zip_frames() {
	if command -v unzip >/dev/null 2>&1; then
		unzip -l "$1" | grep -c 'frame_[0-9]*\.png' || true
	elif command -v docker >/dev/null 2>&1; then
		docker run --rm -i alpine:3.25 sh -c 'cat >/tmp/z.zip && unzip -l /tmp/z.zip' <"$1" |
			grep -c 'frame_[0-9]*\.png' || true
	else
		die "unzip (ou docker) necessário para listar o ZIP"
	fi
}

# random_suffix: sufixo único para e-mails de teste.
random_suffix() {
	printf '%s-%s-%s' "$(date +%s)" "$$" "$(od -An -N2 -tu2 /dev/urandom | tr -d ' ')"
}
