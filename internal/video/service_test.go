package video

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"strings"
	"testing"
	"testing/iotest"

	"github.com/google/uuid"

	"github.com/AuroNet0/fiapx/internal/storage"
)

// mp4Header são os primeiros bytes de um MP4 (caixa ftyp), suficientes para a
// detecção de tipo pelos magic bytes.
var mp4Header = []byte("\x00\x00\x00\x20ftypisom\x00\x00\x02\x00isomiso2avc1mp41")

func mp4Content(extra int) []byte {
	return append(append([]byte{}, mp4Header...), bytes.Repeat([]byte{0xAB}, extra)...)
}

// recorder registra a ordem das operações entre os fakes.
type recorder struct{ ops []string }

func (r *recorder) add(op string) { r.ops = append(r.ops, op) }

type fakeStore struct {
	rec       *recorder
	videos    map[uuid.UUID]Video
	createErr error
	deleteErr error
	listErr   error
	getErr    error
	gotLimit  int
	gotOffset int
}

func newFakeStore(rec *recorder) *fakeStore {
	return &fakeStore{rec: rec, videos: map[uuid.UUID]Video{}}
}

func (f *fakeStore) Create(_ context.Context, v Video) (Video, error) {
	f.rec.add("db.create")
	if f.createErr != nil {
		return Video{}, f.createErr
	}
	f.videos[v.ID] = v
	return v, nil
}

func (f *fakeStore) Delete(_ context.Context, id uuid.UUID) error {
	f.rec.add("db.delete")
	if f.deleteErr != nil {
		return f.deleteErr
	}
	delete(f.videos, id)
	return nil
}

func (f *fakeStore) ListByUser(_ context.Context, userID uuid.UUID, limit, offset int) ([]Video, error) {
	f.gotLimit, f.gotOffset = limit, offset
	if f.listErr != nil {
		return nil, f.listErr
	}
	var out []Video
	for _, v := range f.videos {
		if v.UserID == userID {
			out = append(out, v)
		}
	}
	return out, nil
}

func (f *fakeStore) GetByIDAndUser(_ context.Context, id, userID uuid.UUID) (Video, error) {
	if f.getErr != nil {
		return Video{}, f.getErr
	}
	v, ok := f.videos[id]
	if !ok || v.UserID != userID {
		return Video{}, ErrNotFound
	}
	return v, nil
}

type fakeFiles struct {
	rec       *recorder
	files     map[string][]byte
	saveErr   error
	removeErr error
	openErr   error
}

func newFakeFiles(rec *recorder) *fakeFiles {
	return &fakeFiles{rec: rec, files: map[string][]byte{}}
}

func (f *fakeFiles) Save(rel string, r io.Reader) (int64, error) {
	f.rec.add("file.save")
	data, err := io.ReadAll(r)
	if err != nil {
		return 0, err
	}
	if f.saveErr != nil {
		return 0, f.saveErr
	}
	f.files[rel] = data
	return int64(len(data)), nil
}

func (f *fakeFiles) Open(rel string) (storage.File, error) {
	if f.openErr != nil {
		return nil, f.openErr
	}
	if _, ok := f.files[rel]; !ok {
		return nil, storage.ErrNotFound
	}
	return nil, nil // o conteúdo não importa para o serviço
}

func (f *fakeFiles) Remove(rel string) error {
	f.rec.add("file.remove")
	if f.removeErr != nil {
		return f.removeErr
	}
	delete(f.files, rel)
	return nil
}

type fakePublisher struct {
	rec       *recorder
	err       error
	published []uuid.UUID
}

func (f *fakePublisher) PublishProcess(_ context.Context, id uuid.UUID) error {
	f.rec.add("queue.publish")
	if f.err != nil {
		return f.err
	}
	f.published = append(f.published, id)
	return nil
}

type env struct {
	rec   *recorder
	store *fakeStore
	files *fakeFiles
	pub   *fakePublisher
	svc   *Service
}

func newEnv(t *testing.T) env {
	t.Helper()
	rec := &recorder{}
	e := env{rec: rec, store: newFakeStore(rec), files: newFakeFiles(rec), pub: &fakePublisher{rec: rec}}
	svc, err := NewService(e.store, e.files, e.pub, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	e.svc = svc
	return e
}

func TestNewServiceValidation(t *testing.T) {
	if _, err := NewService(nil, nil, nil, nil); err == nil {
		t.Error("dependências nulas deveriam falhar")
	}
}

func TestUploadSuccessOrder(t *testing.T) {
	e := newEnv(t)
	user := uuid.New()
	content := mp4Content(10_000) // maior que o trecho lido para detecção

	v, err := e.svc.Upload(context.Background(), user, "C:\\Users\\maria\\Férias 2026.MP4", bytes.NewReader(content))
	if err != nil {
		t.Fatalf("Upload() erro inesperado: %v", err)
	}

	if got := strings.Join(e.rec.ops, ","); got != "file.save,db.create,queue.publish" {
		t.Errorf("ordem = %s, esperado file.save,db.create,queue.publish", got)
	}
	if v.Status != StatusPending || v.UserID != user || v.OriginalName != "Férias 2026.MP4" {
		t.Errorf("vídeo = %+v", v)
	}
	saved, ok := e.files.files[storage.UploadPath(v.ID, ".mp4")]
	if !ok {
		t.Fatalf("arquivo não salvo em uploads/<id>.mp4: %v", e.files.files)
	}
	if !bytes.Equal(saved, content) {
		t.Errorf("conteúdo salvo difere do enviado (%d de %d bytes)", len(saved), len(content))
	}
	if len(e.pub.published) != 1 || e.pub.published[0] != v.ID {
		t.Errorf("publicado = %v", e.pub.published)
	}
}

func TestUploadSmallFileKeepsContent(t *testing.T) {
	e := newEnv(t)
	v, err := e.svc.Upload(context.Background(), uuid.New(), "v.mp4", bytes.NewReader(mp4Header))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(e.files.files[v.UploadPath()], mp4Header) {
		t.Error("arquivo menor que o trecho de detecção foi alterado")
	}
}

func TestUploadPublishFailureCleansUp(t *testing.T) {
	e := newEnv(t)
	e.pub.err = errors.New("connection refused")

	_, err := e.svc.Upload(context.Background(), uuid.New(), "v.mp4", bytes.NewReader(mp4Content(100)))

	if !errors.Is(err, ErrQueueUnavailable) {
		t.Fatalf("erro = %v, esperado ErrQueueUnavailable", err)
	}
	if got := strings.Join(e.rec.ops, ","); got != "file.save,db.create,queue.publish,db.delete,file.remove" {
		t.Errorf("ordem = %s", got)
	}
	if len(e.store.videos) != 0 || len(e.files.files) != 0 {
		t.Errorf("sobrou registro (%d) ou arquivo (%d)", len(e.store.videos), len(e.files.files))
	}
}

func TestUploadPublishFailureCleanupErrorsStillReturn503(t *testing.T) {
	e := newEnv(t)
	e.pub.err = errors.New("broker fora")
	e.store.deleteErr = errors.New("banco fora")
	e.files.removeErr = errors.New("disco fora")

	_, err := e.svc.Upload(context.Background(), uuid.New(), "v.mp4", bytes.NewReader(mp4Content(100)))
	if !errors.Is(err, ErrQueueUnavailable) {
		t.Fatalf("erro = %v, esperado ErrQueueUnavailable", err)
	}
	if got := strings.Join(e.rec.ops, ","); got != "file.save,db.create,queue.publish,db.delete,file.remove" {
		t.Errorf("deveria tentar as duas limpezas mesmo com erro: %s", got)
	}
}

func TestUploadInsertFailureRemovesFile(t *testing.T) {
	e := newEnv(t)
	e.store.createErr = errors.New("banco fora")

	_, err := e.svc.Upload(context.Background(), uuid.New(), "v.mp4", bytes.NewReader(mp4Content(100)))

	if err == nil || errors.Is(err, ErrQueueUnavailable) {
		t.Fatalf("erro = %v, esperado erro interno", err)
	}
	if got := strings.Join(e.rec.ops, ","); got != "file.save,db.create,file.remove" {
		t.Errorf("ordem = %s", got)
	}
	if len(e.files.files) != 0 || len(e.pub.published) != 0 {
		t.Error("arquivo deveria ser removido e nada publicado")
	}
}

func TestUploadSaveFailure(t *testing.T) {
	e := newEnv(t)
	e.files.saveErr = errors.New("disco cheio")
	if _, err := e.svc.Upload(context.Background(), uuid.New(), "v.mp4", bytes.NewReader(mp4Content(100))); err == nil {
		t.Fatal("deveria falhar")
	}
	if got := strings.Join(e.rec.ops, ","); got != "file.save" {
		t.Errorf("nada além do save deveria acontecer: %s", got)
	}
}

func TestUploadReaderErrorWhileSniffing(t *testing.T) {
	e := newEnv(t)
	boom := errors.New("cliente desconectou")
	_, err := e.svc.Upload(context.Background(), uuid.New(), "v.mp4", iotest.ErrReader(boom))
	if !errors.Is(err, boom) {
		t.Errorf("erro = %v, esperado o erro do reader", err)
	}
	if len(e.rec.ops) != 0 {
		t.Errorf("nenhuma operação deveria ocorrer: %v", e.rec.ops)
	}
}

func TestUploadRejects(t *testing.T) {
	tests := []struct {
		name    string
		file    string
		content []byte
		want    error
	}{
		{"extensão não suportada", "video.txt", mp4Content(10), ErrUnsupportedFormat},
		{"sem extensão", "video", mp4Content(10), ErrUnsupportedFormat},
		{"nome vazio", "   ", mp4Content(10), ErrMissingOriginalName},
		{"texto renomeado", "nao-e-video.mp4", []byte("isto é só um texto qualquer\n"), ErrInvalidContent},
		{"imagem PNG renomeada", "foto.mkv", []byte("\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR"), ErrInvalidContent},
		{"arquivo vazio", "vazio.mp4", nil, ErrInvalidContent},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newEnv(t)
			_, err := e.svc.Upload(context.Background(), uuid.New(), tt.file, bytes.NewReader(tt.content))
			if !errors.Is(err, tt.want) {
				t.Errorf("erro = %v, esperado %v", err, tt.want)
			}
			if len(e.rec.ops) != 0 {
				t.Errorf("nada deveria ser gravado/publicado: %v", e.rec.ops)
			}
		})
	}
}

func TestUploadRequiresUser(t *testing.T) {
	if _, err := newEnv(t).svc.Upload(context.Background(), uuid.Nil, "v.mp4", bytes.NewReader(mp4Content(1))); err == nil {
		t.Error("usuário vazio deveria falhar")
	}
}

func TestUnsupportedFormatMessageListsAllExtensions(t *testing.T) {
	for _, ext := range []string{"mp4", "avi", "mov", "mkv", "wmv", "flv", "webm"} {
		if !strings.Contains(ErrUnsupportedFormat.Error(), ext) {
			t.Errorf("mensagem %q não lista %s", ErrUnsupportedFormat, ext)
		}
	}
}

func TestList(t *testing.T) {
	e := newEnv(t)
	user := uuid.New()
	e.store.videos[uuid.New()] = Video{UserID: user}
	e.store.videos[uuid.New()] = Video{UserID: uuid.New()}

	tests := []struct {
		name                string
		limit, offset       int
		wantLimit, wantOffs int
	}{
		{"padrão", 0, 0, 20, 0},
		{"explícito", 5, 10, 5, 10},
		{"acima do máximo", 1000, 0, 100, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			page, err := e.svc.List(context.Background(), user, tt.limit, tt.offset)
			if err != nil {
				t.Fatal(err)
			}
			if page.Limit != tt.wantLimit || page.Offset != tt.wantOffs || e.store.gotLimit != tt.wantLimit || e.store.gotOffset != tt.wantOffs {
				t.Errorf("página = %d/%d, store recebeu %d/%d", page.Limit, page.Offset, e.store.gotLimit, e.store.gotOffset)
			}
			if len(page.Items) != 1 {
				t.Errorf("itens = %d, esperado só os do usuário (1)", len(page.Items))
			}
		})
	}

	for _, bad := range [][2]int{{-1, 0}, {10, -1}} {
		if _, err := e.svc.List(context.Background(), user, bad[0], bad[1]); !errors.Is(err, ErrInvalidPagination) {
			t.Errorf("List(%v) erro = %v", bad, err)
		}
	}
	e.store.listErr = errors.New("banco fora")
	if _, err := e.svc.List(context.Background(), user, 0, 0); err == nil {
		t.Error("erro do store deveria ser propagado")
	}
}

func TestGetOnlyOwner(t *testing.T) {
	e := newEnv(t)
	owner, other := uuid.New(), uuid.New()
	id := uuid.New()
	e.store.videos[id] = Video{ID: id, UserID: owner}

	if _, err := e.svc.Get(context.Background(), owner, id); err != nil {
		t.Errorf("dono: %v", err)
	}
	if _, err := e.svc.Get(context.Background(), other, id); !errors.Is(err, ErrNotFound) {
		t.Errorf("outro usuário: erro = %v, esperado ErrNotFound", err)
	}
	e.store.getErr = errors.New("banco fora")
	if _, err := e.svc.Get(context.Background(), owner, id); err == nil || errors.Is(err, ErrNotFound) {
		t.Errorf("erro de infraestrutura = %v", err)
	}
}

func TestOpenZip(t *testing.T) {
	e := newEnv(t)
	owner := uuid.New()
	mk := func(status Status, zip string) uuid.UUID {
		id := uuid.New()
		e.store.videos[id] = Video{ID: id, UserID: owner, Status: status, ZipPath: zip}
		return id
	}
	done := mk(StatusCompleted, "outputs/ok.zip")
	e.files.files["outputs/ok.zip"] = []byte("zip")

	if _, _, err := e.svc.OpenZip(context.Background(), owner, done); err != nil {
		t.Errorf("CONCLUIDO: %v", err)
	}
	for _, st := range []Status{StatusPending, StatusProcessing, StatusFailed} {
		if _, _, err := e.svc.OpenZip(context.Background(), owner, mk(st, "")); !errors.Is(err, ErrNotReady) {
			t.Errorf("%s: erro = %v, esperado ErrNotReady", st, err)
		}
	}
	if _, _, err := e.svc.OpenZip(context.Background(), uuid.New(), done); !errors.Is(err, ErrNotFound) {
		t.Errorf("outro usuário: erro = %v", err)
	}
	if _, _, err := e.svc.OpenZip(context.Background(), owner, mk(StatusCompleted, "")); err == nil {
		t.Error("CONCLUIDO sem zip_path deveria ser erro")
	}
	if _, _, err := e.svc.OpenZip(context.Background(), owner, mk(StatusCompleted, "outputs/sumiu.zip")); err == nil {
		t.Error("ZIP ausente no storage deveria ser erro")
	}
}

func TestVideoPaths(t *testing.T) {
	id := uuid.MustParse("11111111-2222-3333-4444-555555555555")
	v := Video{ID: id, OriginalName: "Meu Vídeo.WebM"}
	if v.Ext() != ".webm" || v.UploadPath() != "uploads/11111111-2222-3333-4444-555555555555.webm" {
		t.Errorf("Ext = %q, UploadPath = %q", v.Ext(), v.UploadPath())
	}
}
