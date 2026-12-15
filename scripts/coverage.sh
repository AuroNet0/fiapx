#!/bin/sh
# Cobertura dos pacotes internal/ (sem cmd/, que só faz a ligação dos
# componentes, e sem internal/observability/obstest, que é helper de testes).
# Gera coverage.out e coverage.html, mostra a cobertura por pacote e falha
# (exit 1) se o total ficar abaixo de COVER_MIN.
#
#   COVER_MIN=80   meta mínima, em %
#   RACE=-race     ativa o detector de corrida (usado no CI)
#
# No CI, com GITHUB_STEP_SUMMARY definido, escreve também o resumo em Markdown.
set -eu

COVER_MIN=${COVER_MIN:-80}
RACE=${RACE:-}

pkgs=$(go list ./internal/... | grep -v '/obstest$')
# shellcheck disable=SC2086 # RACE e pkgs são listas de palavras
go test $RACE -count=1 -covermode=atomic -coverprofile=coverage.out $pkgs | tee coverage.txt
go tool cover -html=coverage.out -o coverage.html

total=$(go tool cover -func=coverage.out | awk '/^total:/ { sub("%", "", $3); print $3 }')

echo
echo "cobertura por pacote:"
awk '$1 == "ok" { sub("github.com/AuroNet0/fiapx/", "", $2); printf "  %-28s %s\n", $2, $5 }' coverage.txt
echo "  total                        ${total}% (meta: ${COVER_MIN}%)"

if [ -n "${GITHUB_STEP_SUMMARY:-}" ]; then
	{
		echo "### Cobertura de testes"
		echo
		echo "| Pacote | Cobertura |"
		echo "|---|---:|"
		awk '$1 == "ok" { sub("github.com/AuroNet0/fiapx/", "", $2); printf "| `%s` | %s |\n", $2, $5 }' coverage.txt
		echo "| **total** | **${total}%** |"
		echo
		echo "Meta mínima: ${COVER_MIN}%."
	} >>"$GITHUB_STEP_SUMMARY"
fi

if ! awk -v t="$total" -v m="$COVER_MIN" 'BEGIN { exit !(t + 0 >= m + 0) }'; then
	echo "erro: cobertura ${total}% abaixo da meta de ${COVER_MIN}%" >&2
	exit 1
fi
