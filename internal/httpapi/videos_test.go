package httpapi

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/AuroNet0/fiapx/internal/auth"
	"github.com/AuroNet0/fiapx/internal/storage"
	"github.com/AuroNet0/fiapx/internal/video"
)

// fakeVideos simula o serviço. Upload lê todo o reader (como o storage faria),
// então o limite de tamanho do handler é exercitado de verdade.
type fakeVideos struct {
	uploadErr  error
	uploaded   []byte
	gotName    string
	gotUser    uuid.UUID
	uploadID   uuid.UUID
	uploadCall int

	page    video.Page
	listErr error
	gotLim  int
	gotOff  int

	videos map[uuid.UUID]video.Video // por id; dono em UserID
	getErr error

	zipPath string
	zipErr  error
}

func (f *fakeVideos) Upload(_ context.Context, userID uuid.UUID, name string, r io.Reader) (video.Video, error) {
	f.uploadCall++
	f.gotUser, f.gotName = userID, name
	data, err := io.ReadAll(r)
	if err != nil {
		return video.Video{}, fmt.Errorf("salvar arquivo: %w", err)
	}
	f.uploaded = data
	if f.uploadErr != nil {
		return video.Video{}, f.uploadErr
	}
	if f.uploadID == uuid.Nil {
		f.uploadID = uuid.New()
	}
	return video.Video{ID: f.uploadID, UserID: userID, OriginalName: name, Status: video.StatusPending}, nil
}

func (f *fakeVideos) List(_ context.Context, _ uuid.UUID, limit, offset int) (video.Page, error) {
	f.gotLim, f.gotOff = limit, offset
	if f.listErr != nil {
		return video.Page{}, f.listErr
	}
	return f.page, nil
}

func (f *fakeVideos) Get(_ context.Context, userID, id uuid.UUID) (video.Video, error) {
	if f.getErr != nil {
		return video.Video{}, f.getErr
	}
	v, ok := f.videos[id]
	if !ok || v.UserID != userID {
		return video.Video{}, video.ErrNotFound
	}
	return v, nil
}

func (f *fakeVideos) OpenZip(ctx context.Context, userID, id uuid.UUID) (video.Video, storage.File, error) {
	v, err := f.Get(ctx, userID, id)
	if err != nil {
		return video.Video{}, nil, err
	}
	if f.zipErr != nil {
		return video.Video{}, nil, f.zipErr
	}
	if v.Status != video.StatusCompleted {
		return video.Video{}, nil, video.ErrNotReady
	}
	file, err := os.Open(f.zipPath)
	if err != nil {
		return video.Video{}, nil, err
	}
	return v, file, nil
}

var testUser = uuid.MustParse("aaaaaaaa-0000-0000-0000-000000000001")

// videoEnv monta o roteador com um usuário autenticado (testUser).
func videoEnv(t *testing.T, fv *fakeVideos, maxUpload int64) testEnv {
	t.Helper()
	return newEnvDeps(t, func(d *Deps) {
		d.Validator = fakeValidator{claims: auth.Claims{UserID: testUser, Email: "a@b.com"}}
		d.Videos = fv
		d.MaxUploadBytes = maxUpload
	})
}

var bearer = map[string]string{"Authorization": "Bearer token"}

type formPart struct {
	field, filename string
	content         []byte
}

func multipartBody(t *testing.T, parts ...formPart) (string, string) {
	t.Helper()
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	for _, p := range parts {
		var pw io.Writer
		var err error
		if p.filename == "" {
			pw, err = w.CreateFormField(p.field)
		} else {
			pw, err = w.CreateFormFile(p.field, p.filename)
		}
		if err != nil {
			t.Fatal(err)
		}
		if _, err := pw.Write(p.content); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.String(), w.FormDataContentType()
}

func (e testEnv) upload(t *testing.T, parts ...formPart) *httptest.ResponseRecorder {
	t.Helper()
	body, ct := multipartBody(t, parts...)
	req := httptest.NewRequest(http.MethodPost, "/videos", strings.NewReader(body))
	req.Header.Set("Content-Type", ct)
	req.Header.Set("Authorization", "Bearer token")
	w := httptest.NewRecorder()
	e.router.ServeHTTP(w, req)
	return w
}

func TestUploadAccepted(t *testing.T) {
	fv := &fakeVideos{uploadID: uuid.MustParse("bbbbbbbb-0000-0000-0000-000000000002")}
	env := videoEnv(t, fv, 1<<20)
	content := bytes.Repeat([]byte("v"), 64*1024)

	w := env.upload(t,
		formPart{field: "descricao", content: []byte("campo extra antes do vídeo")},
		formPart{field: "video", filename: "ferias.mp4", content: content},
	)

	if w.Code != http.StatusAccepted {
		t.Fatalf("status = %d, corpo = %s", w.Code, w.Body)
	}
	if !bytes.Equal(fv.uploaded, content) || fv.gotName != "ferias.mp4" || fv.gotUser != testUser {
		t.Errorf("serviço recebeu %d bytes, nome %q, usuário %s", len(fv.uploaded), fv.gotName, fv.gotUser)
	}
	body := decode(t, w)
	links, _ := body["links"].(map[string]any)
	id := "bbbbbbbb-0000-0000-0000-000000000002"
	if body["id"] != id || body["status"] != "PENDENTE" ||
		links["self"] != "/videos/"+id || links["download"] != "/videos/"+id+"/download" {
		t.Errorf("corpo = %v", body)
	}
	if w.Header().Get("Location") != "/videos/"+id {
		t.Errorf("Location = %q", w.Header().Get("Location"))
	}
}

func TestUploadErrors(t *testing.T) {
	tests := []struct {
		name    string
		err     error
		status  int
		wantMsg string
	}{
		{"extensão", video.ErrUnsupportedFormat, 400, "mp4, avi, mov, mkv, wmv, flv, webm"},
		{"conteúdo", video.ErrInvalidContent, 400, "não é um vídeo válido"},
		{"sem nome", video.ErrMissingOriginalName, 400, "deve conter um arquivo"},
		{"fila fora", fmt.Errorf("%w: dial tcp 10.0.0.9:5672: connection refused", video.ErrQueueUnavailable), 503, "tente novamente"},
		{"interno", errors.New("pq: disco cheio em /var/lib"), 500, "erro interno"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			env := videoEnv(t, &fakeVideos{uploadErr: tt.err}, 1<<20)
			w := env.upload(t, formPart{field: "video", filename: "v.mp4", content: []byte("x")})
			assertError(t, w, tt.status)
			if !strings.Contains(w.Body.String(), tt.wantMsg) {
				t.Errorf("mensagem = %s, esperado conter %q", w.Body, tt.wantMsg)
			}
			for _, leak := range []string{"10.0.0.9", "/var/lib", "connection refused"} {
				if strings.Contains(w.Body.String(), leak) {
					t.Errorf("detalhe interno vazou: %s", w.Body)
				}
			}
			if tt.status == 503 && w.Header().Get("Retry-After") == "" {
				t.Error("503 deveria ter Retry-After")
			}
		})
	}
}

func TestUploadTooLarge(t *testing.T) {
	fv := &fakeVideos{}
	env := videoEnv(t, fv, 1024)
	w := env.upload(t, formPart{field: "video", filename: "grande.mp4", content: bytes.Repeat([]byte("x"), 2048)})
	assertError(t, w, http.StatusRequestEntityTooLarge)
	if !strings.Contains(w.Body.String(), "limite de 1 KB") {
		t.Errorf("mensagem = %s", w.Body)
	}
	if len(fv.uploaded) != 0 {
		t.Error("o serviço não deveria concluir o upload")
	}
}

func TestUploadExactlyAtLimit(t *testing.T) {
	fv := &fakeVideos{}
	env := videoEnv(t, fv, 1024)
	w := env.upload(t, formPart{field: "video", filename: "v.mp4", content: bytes.Repeat([]byte("x"), 1024)})
	if w.Code != http.StatusAccepted || len(fv.uploaded) != 1024 {
		t.Errorf("status = %d, bytes = %d", w.Code, len(fv.uploaded))
	}
}

func TestUploadContentLengthPrecheck(t *testing.T) {
	fv := &fakeVideos{}
	env := videoEnv(t, fv, 1024)
	body, ct := multipartBody(t, formPart{field: "video", filename: "v.mp4", content: []byte("x")})
	req := httptest.NewRequest(http.MethodPost, "/videos", strings.NewReader(body))
	req.Header.Set("Content-Type", ct)
	req.Header.Set("Authorization", "Bearer token")
	req.ContentLength = 10 << 20 // declarado acima do limite
	w := httptest.NewRecorder()
	env.router.ServeHTTP(w, req)

	assertError(t, w, http.StatusRequestEntityTooLarge)
	if fv.uploadCall != 0 {
		t.Error("o serviço não deveria ser chamado")
	}
}

func TestUploadBadRequests(t *testing.T) {
	env := videoEnv(t, &fakeVideos{}, 1<<20)

	w := env.do(http.MethodPost, "/videos", `{"video":"x"}`, bearer)
	assertError(t, w, http.StatusBadRequest)

	w = env.upload(t, formPart{field: "outro", filename: "v.mp4", content: []byte("x")})
	assertError(t, w, http.StatusBadRequest)

	req := httptest.NewRequest(http.MethodPost, "/videos", strings.NewReader("--x\r\nlixo"))
	req.Header.Set("Content-Type", "multipart/form-data; boundary=x")
	req.Header.Set("Authorization", "Bearer token")
	rec := httptest.NewRecorder()
	env.router.ServeHTTP(rec, req)
	assertError(t, rec, http.StatusBadRequest)
}

func TestVideoRoutesRequireAuth(t *testing.T) {
	env := defaultEnv(t) // validator sempre recusa
	id := uuid.NewString()
	for _, r := range []struct{ method, path string }{
		{http.MethodPost, "/videos"},
		{http.MethodGet, "/videos"},
		{http.MethodGet, "/videos/" + id},
		{http.MethodGet, "/videos/" + id + "/download"},
	} {
		assertError(t, env.do(r.method, r.path, "", bearer), http.StatusUnauthorized)
	}
}

func TestListVideos(t *testing.T) {
	now := time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)
	done := video.Video{ID: uuid.New(), OriginalName: "a.mp4", Status: video.StatusCompleted, FrameCount: 5, ZipPath: "outputs/x.zip", CreatedAt: now, UpdatedAt: now}
	failed := video.Video{ID: uuid.New(), OriginalName: "b.mp4", Status: video.StatusFailed, ErrorMessage: "arquivo de vídeo inválido ou corrompido"}
	failedNoMsg := video.Video{ID: uuid.New(), OriginalName: "c.mp4", Status: video.StatusFailed}
	pending := video.Video{ID: uuid.New(), OriginalName: "d.mp4", Status: video.StatusPending}
	fv := &fakeVideos{page: video.Page{Items: []video.Video{done, failed, failedNoMsg, pending}, Limit: 20, Offset: 0}}
	env := videoEnv(t, fv, 1<<20)

	w := env.do(http.MethodGet, "/videos", "", bearer)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d", w.Code)
	}
	body := decode(t, w)
	items, _ := body["items"].([]any)
	if len(items) != 4 || body["limit"] != float64(20) || body["offset"] != float64(0) {
		t.Fatalf("corpo = %v", body)
	}
	it := func(i int) map[string]any { return items[i].(map[string]any) }

	if it(0)["download_url"] != "/videos/"+done.ID.String()+"/download" || it(0)["frame_count"] != float64(5) ||
		it(0)["created_at"] != "2026-12-14T12:00:00Z" || it(0)["error"] != nil {
		t.Errorf("item CONCLUIDO = %v", it(0))
	}
	if it(1)["error"] != "arquivo de vídeo inválido ou corrompido" || it(1)["download_url"] != nil {
		t.Errorf("item ERRO = %v", it(1))
	}
	if it(2)["error"] != genericProcessingError {
		t.Errorf("item ERRO sem mensagem = %v", it(2))
	}
	if it(3)["download_url"] != nil || it(3)["error"] != nil || it(3)["status"] != "PENDENTE" {
		t.Errorf("item PENDENTE = %v", it(3))
	}
	if _, ok := it(0)["zip_path"]; ok {
		t.Error("zip_path (caminho interno) não deveria ser exposto")
	}
}

func TestListVideosEmptyIsArray(t *testing.T) {
	env := videoEnv(t, &fakeVideos{page: video.Page{Limit: 20}}, 1<<20)
	w := env.do(http.MethodGet, "/videos", "", bearer)
	if !strings.Contains(w.Body.String(), `"items":[]`) {
		t.Errorf("lista vazia deveria ser [], corpo = %s", w.Body)
	}
}

func TestListVideosPagination(t *testing.T) {
	fv := &fakeVideos{}
	env := videoEnv(t, fv, 1<<20)

	if w := env.do(http.MethodGet, "/videos?limit=5&offset=10", "", bearer); w.Code != http.StatusOK || fv.gotLim != 5 || fv.gotOff != 10 {
		t.Errorf("status = %d, repassado %d/%d", w.Code, fv.gotLim, fv.gotOff)
	}
	for _, q := range []string{"limit=abc", "offset=1.5"} {
		assertError(t, env.do(http.MethodGet, "/videos?"+q, "", bearer), http.StatusBadRequest)
	}
	fv.listErr = video.ErrInvalidPagination
	assertError(t, env.do(http.MethodGet, "/videos?limit=-1", "", bearer), http.StatusBadRequest)
	fv.listErr = errors.New("banco fora")
	assertError(t, env.do(http.MethodGet, "/videos", "", bearer), http.StatusInternalServerError)
}

func TestGetVideo(t *testing.T) {
	mine := video.Video{ID: uuid.New(), UserID: testUser, OriginalName: "a.mp4", Status: video.StatusProcessing}
	others := video.Video{ID: uuid.New(), UserID: uuid.New(), OriginalName: "b.mp4", Status: video.StatusPending}
	fv := &fakeVideos{videos: map[uuid.UUID]video.Video{mine.ID: mine, others.ID: others}}
	env := videoEnv(t, fv, 1<<20)

	w := env.do(http.MethodGet, "/videos/"+mine.ID.String(), "", bearer)
	if w.Code != http.StatusOK || decode(t, w)["status"] != "PROCESSANDO" {
		t.Errorf("próprio vídeo: status = %d, corpo = %s", w.Code, w.Body)
	}
	assertError(t, env.do(http.MethodGet, "/videos/"+others.ID.String(), "", bearer), http.StatusNotFound)
	assertError(t, env.do(http.MethodGet, "/videos/nao-e-uuid", "", bearer), http.StatusNotFound)
	fv.getErr = errors.New("banco fora")
	assertError(t, env.do(http.MethodGet, "/videos/"+mine.ID.String(), "", bearer), http.StatusInternalServerError)
}

func TestDownloadVideo(t *testing.T) {
	zip := filepath.Join(t.TempDir(), "frames.zip")
	if err := os.WriteFile(zip, []byte("PK\x03\x04conteudo-zip"), 0o644); err != nil {
		t.Fatal(err)
	}
	done := video.Video{ID: uuid.New(), UserID: testUser, OriginalName: `ma"l\icioso.mp4`, Status: video.StatusCompleted}
	pending := video.Video{ID: uuid.New(), UserID: testUser, Status: video.StatusPending}
	others := video.Video{ID: uuid.New(), UserID: uuid.New(), Status: video.StatusCompleted}
	fv := &fakeVideos{zipPath: zip, videos: map[uuid.UUID]video.Video{done.ID: done, pending.ID: pending, others.ID: others}}
	env := videoEnv(t, fv, 1<<20)

	w := env.do(http.MethodGet, "/videos/"+done.ID.String()+"/download", "", bearer)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, corpo = %s", w.Code, w.Body)
	}
	if w.Body.String() != "PK\x03\x04conteudo-zip" {
		t.Errorf("corpo = %q", w.Body)
	}
	if ct := w.Header().Get("Content-Type"); ct != "application/zip" {
		t.Errorf("Content-Type = %q", ct)
	}
	wantCD := fmt.Sprintf(`attachment; filename="frames_%s.zip"`, done.ID)
	if cd := w.Header().Get("Content-Disposition"); cd != wantCD {
		t.Errorf("Content-Disposition = %q, esperado %q", cd, wantCD)
	}

	assertError(t, env.do(http.MethodGet, "/videos/"+pending.ID.String()+"/download", "", bearer), http.StatusConflict)
	assertError(t, env.do(http.MethodGet, "/videos/"+others.ID.String()+"/download", "", bearer), http.StatusNotFound)
	assertError(t, env.do(http.MethodGet, "/videos/xyz/download", "", bearer), http.StatusNotFound)
	fv.zipErr = errors.New("storage: arquivo sumiu")
	assertError(t, env.do(http.MethodGet, "/videos/"+done.ID.String()+"/download", "", bearer), http.StatusInternalServerError)
}

func TestDownloadRange(t *testing.T) {
	zip := filepath.Join(t.TempDir(), "frames.zip")
	if err := os.WriteFile(zip, []byte("0123456789"), 0o644); err != nil {
		t.Fatal(err)
	}
	done := video.Video{ID: uuid.New(), UserID: testUser, Status: video.StatusCompleted}
	env := videoEnv(t, &fakeVideos{zipPath: zip, videos: map[uuid.UUID]video.Video{done.ID: done}}, 1<<20)

	w := env.do(http.MethodGet, "/videos/"+done.ID.String()+"/download", "", map[string]string{"Authorization": "Bearer t", "Range": "bytes=2-4"})
	if w.Code != http.StatusPartialContent || w.Body.String() != "234" {
		t.Errorf("range: status = %d, corpo = %q", w.Code, w.Body)
	}
}

func TestReadyzChecksQueue(t *testing.T) {
	env := newEnvDeps(t, func(d *Deps) { d.Queue = fakePinger{err: errors.New("amqp: closed")} })
	w := env.do(http.MethodGet, "/readyz", "", nil)
	assertError(t, w, http.StatusServiceUnavailable)
	if !strings.Contains(w.Body.String(), "RabbitMQ") || strings.Contains(w.Body.String(), "amqp: closed") {
		t.Errorf("corpo = %s", w.Body)
	}
}

func TestLimitReader(t *testing.T) {
	read := func(data string, n int64) (string, error) {
		var out bytes.Buffer
		_, err := io.Copy(&out, newLimitReader(strings.NewReader(data), n))
		return out.String(), err
	}
	if got, err := read("abc", 3); err != nil || got != "abc" {
		t.Errorf("no limite: %q, %v", got, err)
	}
	got, err := read("abcd", 3)
	if !errors.Is(err, video.ErrTooLarge) || got != "abc" {
		t.Errorf("acima do limite: %q, %v", got, err)
	}
	lr := newLimitReader(strings.NewReader("abcd"), 1)
	if _, err := io.ReadAll(lr); !errors.Is(err, video.ErrTooLarge) {
		t.Fatal(err)
	}
	if _, err := lr.Read(make([]byte, 1)); !errors.Is(err, video.ErrTooLarge) {
		t.Errorf("leituras após exceder devem continuar falhando: %v", err)
	}
}

func TestUploadTruncatedBody(t *testing.T) {
	fv := &fakeVideos{}
	env := videoEnv(t, fv, 1<<20)
	body, ct := multipartBody(t, formPart{field: "video", filename: "v.mp4", content: bytes.Repeat([]byte("x"), 4096)})
	truncated := body[:len(body)/2] // sem o delimitador final
	req := httptest.NewRequest(http.MethodPost, "/videos", strings.NewReader(truncated))
	req.Header.Set("Content-Type", ct)
	req.Header.Set("Authorization", "Bearer token")
	w := httptest.NewRecorder()
	env.router.ServeHTTP(w, req)
	assertError(t, w, http.StatusBadRequest)
}

func TestFormatBytes(t *testing.T) {
	tests := map[int64]string{
		524288000: "500 MB",
		1 << 20:   "1 MB",
		1572864:   "1.5 MB",
		50000:     "48.8 KB",
		1024:      "1 KB",
		512:       "512 bytes",
	}
	for n, want := range tests {
		if got := formatBytes(n); got != want {
			t.Errorf("formatBytes(%d) = %q, esperado %q", n, got, want)
		}
	}
}
