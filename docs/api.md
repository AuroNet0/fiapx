# API

Endereço local: `http://localhost:8080`. Os corpos são JSON (exceto o upload, que
é multipart, e o download, que é um ZIP).

**Erros** sempre vêm no formato `{"error": "mensagem"}`:
- as mensagens são genéricas, e o detalhe técnico fica só no log da api;
- qualquer falha inesperada responde **500** com `erro interno, tente novamente mais tarde`.

Erros comuns a todas as rotas:

| Código | Mensagem | Quando |
|---|---|---|
| 404 | `rota não encontrada` | caminho inexistente |
| 405 | `método não permitido` | método errado numa rota existente |
| 400 | `JSON inválido` | corpo JSON malformado (`/auth/*`) |
| 413 | `corpo da requisição maior que 1 MB` | corpo JSON acima de 1 MB (`/auth/*`) |

## Autenticação

As rotas `/me` e `/videos*` exigem o cabeçalho `Authorization: Bearer <token>`,
com o token obtido no login. O token é um JWT HS256 que vale `JWT_TTL` (24 h por padrão).

| Código | Mensagem | Quando |
|---|---|---|
| 401 | `token de acesso ausente` | sem cabeçalho `Authorization` ou sem o esquema `Bearer` (resposta com `WWW-Authenticate: Bearer realm="fiapx"`) |
| 401 | `token de acesso inválido ou expirado` | assinatura, emissor ou validade inválidos |

Cada usuário só enxerga os próprios vídeos: um vídeo de outro usuário responde
**404**, como se não existisse.

## Endpoints

| Método | Rota | Auth | Descrição |
|---|---|---|---|
| POST | `/auth/register` | não | cadastro |
| POST | `/auth/login` | não | login, devolve o token |
| GET | `/me` | sim | usuário do token |
| POST | `/videos` | sim | upload de vídeo (202) |
| GET | `/videos` | sim | lista os vídeos do usuário |
| GET | `/videos/{id}` | sim | status de um vídeo |
| GET | `/videos/{id}/download` | sim | download do ZIP de frames |
| GET | `/healthz` | não | liveness |
| GET | `/readyz` | não | readiness (banco e RabbitMQ) |
| GET | `/metrics` | não | métricas Prometheus |

### POST /auth/register

```json
{ "email": "ana@example.com", "password": "senha-forte-123" }
```

O e-mail é normalizado (espaços removidos e letras minúsculas). A senha precisa
ter de 8 caracteres a 72 bytes, o limite do bcrypt.

| Código | Corpo |
|---|---|
| 201 | `{"id": "<uuid>", "email": "ana@example.com"}` |
| 400 | `e-mail inválido` · `a senha deve ter no mínimo 8 caracteres` · `a senha deve ter no máximo 72 bytes` |
| 409 | `e-mail já cadastrado` |

### POST /auth/login

O corpo é igual ao do cadastro.

| Código | Corpo |
|---|---|
| 200 | `{"access_token": "eyJ...", "token_type": "Bearer", "expires_in": 86400}` |
| 400 | `e-mail e senha são obrigatórios` |
| 401 | `e-mail ou senha inválidos` (a mesma mensagem para e-mail inexistente e para senha errada) |

### GET /me

**200:** `{"id": "<uuid>", "email": "ana@example.com"}`

### POST /videos

O corpo é `multipart/form-data`, com o arquivo no campo **`video`**:
- o arquivo é recebido em stream, sem ser carregado na memória;
- extensões aceitas: mp4, avi, mov, mkv, wmv, flv e webm;
- o conteúdo também é verificado pelos magic bytes (precisa ser `video/*`);
- tamanho máximo: `MAX_UPLOAD_BYTES` (500 MB).

```sh
curl -X POST http://localhost:8080/videos -H "Authorization: Bearer $TOKEN" -F "video=@samples/ok-5s.mp4"
```

| Código | Corpo |
|---|---|
| 202 | `{"id": "<uuid>", "status": "PENDENTE", "links": {"self": "/videos/<uuid>", "download": "/videos/<uuid>/download"}}`, com o cabeçalho `Location: /videos/<uuid>` |
| 400 | `envie o vídeo como multipart/form-data no campo "video"` · `campo "video" ausente` · `o campo "video" deve conter um arquivo` · `formato de arquivo não suportado. Use: mp4, avi, mov, mkv, wmv, flv, webm` · `o conteúdo do arquivo não é um vídeo válido` · `corpo multipart inválido` · `upload incompleto` |
| 413 | `arquivo maior que o limite de 500 MB` |
| 503 | `serviço temporariamente indisponível, tente novamente`: a fila não confirmou o job e o upload foi desfeito (com `Retry-After: 5`) |

O 202 só é enviado depois que o RabbitMQ confirma o job. O processamento
acontece depois: acompanhe pelo `GET /videos/{id}`.

### GET /videos

Query: `limit` (padrão 20, máximo 100) e `offset` (padrão 0). Os vídeos vêm do
mais recente para o mais antigo.

| Código | Corpo |
|---|---|
| 200 | `{"items": [<vídeo>...], "limit": 20, "offset": 0}` (`items` vazio se não houver vídeos) |
| 400 | `parâmetros de paginação inválidos` (valor negativo ou não numérico) |

### GET /videos/{id}

**200** devolve o vídeo:

```json
{
  "id": "f1d6f4fa-1085-4691-a769-8f0dd10e3dce",
  "original_name": "ok-5s.mp4",
  "status": "CONCLUIDO",
  "frame_count": 5,
  "created_at": "2026-12-15T12:29:11.981135Z",
  "updated_at": "2026-12-15T12:29:14.185667Z",
  "download_url": "/videos/f1d6f4fa-1085-4691-a769-8f0dd10e3dce/download"
}
```

- `status` é um de `PENDENTE`, `PROCESSANDO`, `CONCLUIDO` ou `ERRO`.
- `download_url` só aparece no status CONCLUIDO.
- `error` só aparece no status ERRO, com uma mensagem amigável:
  - `Não foi possível processar o vídeo. Verifique se o arquivo é um vídeo válido.` quando o vídeo é inválido;
  - `Falha temporária no processamento. Tente enviar novamente.` quando as tentativas se esgotaram.

| Código | Corpo |
|---|---|
| 404 | `vídeo não encontrado` (id inexistente, id que não é UUID ou vídeo de outro usuário) |

### GET /videos/{id}/download

A resposta **200** é o ZIP, com os frames em `frame_0001.png`, `frame_0002.png` etc.:
- vem com `Content-Type: application/zip` e `Content-Disposition: attachment; filename="frames_<id>.zip"`;
- aceita requisições `Range`.

| Código | Corpo |
|---|---|
| 404 | `vídeo não encontrado` |
| 409 | `o vídeo ainda não foi processado` (status PENDENTE, PROCESSANDO ou ERRO) |

### GET /healthz e GET /readyz

| Rota | 200 | 503 |
|---|---|---|
| `/healthz` | `{"status": "ok"}`: o processo está no ar | - |
| `/readyz` | `{"status": "ok"}`: banco e RabbitMQ respondem | `banco de dados indisponível` ou `RabbitMQ indisponível` |

### GET /metrics

Métricas no formato Prometheus:
- `fiapx_http_requests_total` e `fiapx_http_request_duration_seconds`;
- `fiapx_api_uploads_total{result}`;
- as métricas padrão do Go e do processo.

O worker e o notifier expõem `/metrics` e `/healthz` na porta `METRICS_PORT` (9100),
dentro da rede do compose.

## Coleção do Bruno

A coleção fica em [api-collection/](../api-collection/), no formato `.bru` do
[Bruno](https://www.usebruno.com/), e é versionada com o código.

1. No Bruno, use **Open Collection** e escolha a pasta `api-collection`.
2. Selecione o environment **local** (`baseUrl`, `email` e `password`).
3. Rode na ordem:
   - **register**: 201 na primeira vez e 409 depois;
   - **login**: o script post-response guarda o token em `{{token}}`;
   - **upload**: envia `samples/ok-5s.mp4` (gere antes com `make samples`) e guarda o id em `{{videoId}}`;
   - **list**, **get** e **download**: o download responde 409 até o vídeo ficar CONCLUIDO;
   - **healthz** e **readyz**.

Pela linha de comando, a coleção inteira roda com testes, via o CLI do Bruno
(`@usebruno/cli`, precisa do Node):

```sh
cd api-collection
npx @usebruno/cli run --env local
```
