# legacy/

O monolito original do FIAP X, mantido **só como referência** do ponto de partida
do projeto. Ele não faz parte do build nem dos testes: o `main.go` tem a build
tag `//go:build ignore`, e o Dockerfile daqui não é usado pelo compose nem pelo CI.

- `main.go`: a aplicação inteira num arquivo. Ela recebe o vídeo por um formulário HTML, extrai os frames com o ffmpeg de forma síncrona, na própria requisição, e gera o ZIP. Não tem autenticação, banco, fila nem testes.
- `Dockerfile`: imagem de exemplo "sem boas práticas" (roda `go run` dentro de `golang:1.21-alpine`).

A análise do projeto inicial está em [docs/analise-projeto-inicial.txt](../docs/analise-projeto-inicial.txt).
A arquitetura atual está em [docs/arquitetura.md](../docs/arquitetura.md).
