package httpapi

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"github.com/AuroNet0/fiapx/internal/auth"
	"github.com/AuroNet0/fiapx/internal/observability"
	"github.com/AuroNet0/fiapx/internal/storage"
	"github.com/AuroNet0/fiapx/internal/video"
)

// VideoService são os casos de uso de vídeo usados pelos handlers.
type VideoService interface {
	Upload(ctx context.Context, userID uuid.UUID, originalName string, r io.Reader) (video.Video, error)
	List(ctx context.Context, userID uuid.UUID, limit, offset int) (video.Page, error)
	Get(ctx context.Context, userID, id uuid.UUID) (video.Video, error)
	OpenZip(ctx context.Context, userID, id uuid.UUID) (video.Video, storage.File, error)
}

// multipartOverhead é a folga para cabeçalhos e delimitadores do multipart,
// além do tamanho máximo do vídeo.
const multipartOverhead = 1 << 20 // 1 MB

// genericProcessingError é exibido quando o vídeo está em ERRO sem mensagem.
const genericProcessingError = "não foi possível processar o vídeo"

type videoLinks struct {
	Self     string `json:"self"`
	Download string `json:"download"`
}

type uploadResponse struct {
	ID     string       `json:"id"`
	Status video.Status `json:"status"`
	Links  videoLinks   `json:"links"`
}

type videoResponse struct {
	ID           string       `json:"id"`
	OriginalName string       `json:"original_name"`
	Status       video.Status `json:"status"`
	FrameCount   int          `json:"frame_count"`
	Error        string       `json:"error,omitempty"`
	CreatedAt    time.Time    `json:"created_at"`
	UpdatedAt    time.Time    `json:"updated_at"`
	DownloadURL  string       `json:"download_url,omitempty"`
}

type listResponse struct {
	Items  []videoResponse `json:"items"`
	Limit  int             `json:"limit"`
	Offset int             `json:"offset"`
}

func videoPath(id uuid.UUID) string         { return "/videos/" + id.String() }
func videoDownloadPath(id uuid.UUID) string { return videoPath(id) + "/download" }

func toVideoResponse(v video.Video) videoResponse {
	r := videoResponse{
		ID:           v.ID.String(),
		OriginalName: v.OriginalName,
		Status:       v.Status,
		FrameCount:   v.FrameCount,
		CreatedAt:    v.CreatedAt,
		UpdatedAt:    v.UpdatedAt,
	}
	switch v.Status {
	case video.StatusCompleted:
		r.DownloadURL = videoDownloadPath(v.ID)
	case video.StatusFailed:
		r.Error = v.ErrorMessage
		if r.Error == "" {
			r.Error = genericProcessingError
		}
	}
	return r
}

// uploadVideo recebe o vídeo em stream (multipart, campo "video"), sem
// carregá-lo na memória, e responde 202 assim que o job estiver na fila.
func (h *handlers) uploadVideo(c *gin.Context) {
	h.extendDeadlines(c)
	userID, ok := requireUser(c)
	if !ok {
		return
	}

	maxBody := h.maxUpload + multipartOverhead
	if c.Request.ContentLength > maxBody {
		h.metrics.Upload(observability.UploadTooLarge)
		c.Header("Connection", "close")
		writeError(c, http.StatusRequestEntityTooLarge, h.tooLargeMessage())
		return
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, maxBody)

	mr, err := c.Request.MultipartReader()
	if err != nil {
		h.metrics.Upload(observability.UploadInvalid)
		writeError(c, http.StatusBadRequest, `envie o vídeo como multipart/form-data no campo "video"`)
		return
	}

	for {
		part, err := mr.NextPart()
		if errors.Is(err, io.EOF) {
			h.metrics.Upload(observability.UploadInvalid)
			writeError(c, http.StatusBadRequest, `campo "video" ausente`)
			return
		}
		if err != nil {
			var maxBytes *http.MaxBytesError
			if errors.As(err, &maxBytes) {
				h.uploadError(c, err)
				return
			}
			h.metrics.Upload(observability.UploadInvalid)
			writeError(c, http.StatusBadRequest, "corpo multipart inválido")
			return
		}
		if part.FormName() != "video" {
			continue // NextPart descarta o restante desta parte
		}

		v, err := h.videos.Upload(c.Request.Context(), userID, part.FileName(), newLimitReader(part, h.maxUpload))
		if err != nil {
			h.uploadError(c, err)
			return
		}
		h.metrics.Upload(observability.UploadAccepted)
		c.Header("Location", videoPath(v.ID))
		c.JSON(http.StatusAccepted, uploadResponse{
			ID:     v.ID.String(),
			Status: v.Status,
			Links:  videoLinks{Self: videoPath(v.ID), Download: videoDownloadPath(v.ID)},
		})
		return
	}
}

func (h *handlers) uploadError(c *gin.Context, err error) {
	h.metrics.Upload(uploadResult(err))
	var maxBytes *http.MaxBytesError
	switch {
	case errors.Is(err, video.ErrTooLarge), errors.As(err, &maxBytes):
		c.Header("Connection", "close")
		writeError(c, http.StatusRequestEntityTooLarge, h.tooLargeMessage())
	case errors.Is(err, video.ErrUnsupportedFormat):
		writeError(c, http.StatusBadRequest, video.ErrUnsupportedFormat.Error())
	case errors.Is(err, video.ErrInvalidContent):
		writeError(c, http.StatusBadRequest, video.ErrInvalidContent.Error())
	case errors.Is(err, video.ErrMissingOriginalName):
		writeError(c, http.StatusBadRequest, `o campo "video" deve conter um arquivo`)
	case errors.Is(err, io.ErrUnexpectedEOF):
		// Corpo terminou antes do fim do multipart (cliente interrompeu o envio).
		writeError(c, http.StatusBadRequest, "upload incompleto")
	case errors.Is(err, video.ErrQueueUnavailable):
		c.Header("Retry-After", "5")
		writeError(c, http.StatusServiceUnavailable, video.ErrQueueUnavailable.Error())
	default:
		h.log.Error("falha no upload", "error", err)
		writeError(c, http.StatusInternalServerError, msgInternal)
	}
}

// uploadResult classifica o erro de upload para a métrica fiapx_api_uploads_total.
func uploadResult(err error) string {
	var maxBytes *http.MaxBytesError
	switch {
	case errors.Is(err, video.ErrTooLarge), errors.As(err, &maxBytes):
		return observability.UploadTooLarge
	case errors.Is(err, video.ErrQueueUnavailable):
		return observability.UploadQueueUnavailable
	case errors.Is(err, video.ErrUnsupportedFormat), errors.Is(err, video.ErrInvalidContent),
		errors.Is(err, video.ErrMissingOriginalName), errors.Is(err, io.ErrUnexpectedEOF):
		return observability.UploadInvalid
	default:
		return observability.UploadError
	}
}

func (h *handlers) tooLargeMessage() string {
	return "arquivo maior que o limite de " + formatBytes(h.maxUpload)
}

// formatBytes formata um tamanho para leitura humana (ex.: 500 MB, 48.8 KB).
func formatBytes(n int64) string {
	const kb, mb = 1 << 10, 1 << 20
	format := func(v float64, unit string) string {
		return strings.TrimSuffix(strconv.FormatFloat(v, 'f', 1, 64), ".0") + " " + unit
	}
	switch {
	case n >= mb:
		return format(float64(n)/mb, "MB")
	case n >= kb:
		return format(float64(n)/kb, "KB")
	default:
		return fmt.Sprintf("%d bytes", n)
	}
}

func (h *handlers) listVideos(c *gin.Context) {
	userID, ok := requireUser(c)
	if !ok {
		return
	}
	limit, okL := queryInt(c, "limit")
	offset, okO := queryInt(c, "offset")
	if !okL || !okO {
		writeError(c, http.StatusBadRequest, video.ErrInvalidPagination.Error())
		return
	}
	page, err := h.videos.List(c.Request.Context(), userID, limit, offset)
	if err != nil {
		if errors.Is(err, video.ErrInvalidPagination) {
			writeError(c, http.StatusBadRequest, video.ErrInvalidPagination.Error())
			return
		}
		h.log.Error("falha ao listar vídeos", "error", err)
		writeError(c, http.StatusInternalServerError, msgInternal)
		return
	}
	items := make([]videoResponse, 0, len(page.Items))
	for _, v := range page.Items {
		items = append(items, toVideoResponse(v))
	}
	c.JSON(http.StatusOK, listResponse{Items: items, Limit: page.Limit, Offset: page.Offset})
}

func (h *handlers) getVideo(c *gin.Context) {
	userID, ok := requireUser(c)
	if !ok {
		return
	}
	id, ok := pathID(c)
	if !ok {
		writeError(c, http.StatusNotFound, video.ErrNotFound.Error())
		return
	}
	v, err := h.videos.Get(c.Request.Context(), userID, id)
	if err != nil {
		h.videoError(c, err)
		return
	}
	c.JSON(http.StatusOK, toVideoResponse(v))
}

func (h *handlers) downloadVideo(c *gin.Context) {
	h.extendDeadlines(c)
	userID, ok := requireUser(c)
	if !ok {
		return
	}
	id, ok := pathID(c)
	if !ok {
		writeError(c, http.StatusNotFound, video.ErrNotFound.Error())
		return
	}
	v, f, err := h.videos.OpenZip(c.Request.Context(), userID, id)
	if err != nil {
		h.videoError(c, err)
		return
	}
	defer func() {
		if err := f.Close(); err != nil {
			h.log.Warn("fechar ZIP", "video_id", v.ID, "error", err)
		}
	}()

	var modTime time.Time
	if info, err := f.Stat(); err == nil {
		modTime = info.ModTime()
	}
	// Nome gerado a partir do UUID: nunca usa o nome enviado pelo usuário.
	c.Header("Content-Disposition", fmt.Sprintf(`attachment; filename="frames_%s.zip"`, v.ID))
	c.Header("Content-Type", "application/zip")
	c.Header("X-Content-Type-Options", "nosniff")
	http.ServeContent(c.Writer, c.Request, "", modTime, f)
}

func (h *handlers) videoError(c *gin.Context, err error) {
	switch {
	case errors.Is(err, video.ErrNotFound):
		writeError(c, http.StatusNotFound, video.ErrNotFound.Error())
	case errors.Is(err, video.ErrNotReady):
		writeError(c, http.StatusConflict, video.ErrNotReady.Error())
	default:
		h.log.Error("falha ao acessar vídeo", "error", err)
		writeError(c, http.StatusInternalServerError, msgInternal)
	}
}

// extendDeadlines estende os prazos de leitura/escrita só desta requisição
// (upload/download), mantendo os timeouts curtos do servidor nas demais.
func (h *handlers) extendDeadlines(c *gin.Context) {
	rc := http.NewResponseController(c.Writer)
	deadline := time.Now().Add(h.uploadTimeout)
	if err := rc.SetReadDeadline(deadline); err != nil && !errors.Is(err, http.ErrNotSupported) {
		h.log.Warn("estender prazo de leitura", "error", err)
	}
	if err := rc.SetWriteDeadline(deadline); err != nil && !errors.Is(err, http.ErrNotSupported) {
		h.log.Warn("estender prazo de escrita", "error", err)
	}
}

func pathID(c *gin.Context) (uuid.UUID, bool) {
	id, err := uuid.Parse(c.Param("id"))
	return id, err == nil && id != uuid.Nil
}

// queryInt lê um parâmetro inteiro opcional (ausente = 0).
func queryInt(c *gin.Context, key string) (int, bool) {
	s, present := c.GetQuery(key)
	if !present || s == "" {
		return 0, true
	}
	n, err := strconv.Atoi(s)
	return n, err == nil
}

// limitReader devolve video.ErrTooLarge se a parte tiver mais que n bytes.
type limitReader struct {
	r         io.Reader
	remaining int64
}

func newLimitReader(r io.Reader, n int64) *limitReader {
	return &limitReader{r: r, remaining: n}
}

func (l *limitReader) Read(p []byte) (int, error) {
	if l.remaining < 0 {
		return 0, video.ErrTooLarge
	}
	// Lê no máximo 1 byte além do limite, para detectar o excesso.
	if int64(len(p)) > l.remaining+1 {
		p = p[:l.remaining+1]
	}
	n, err := l.r.Read(p)
	if int64(n) > l.remaining {
		n = int(l.remaining)
		l.remaining = -1
		return n, video.ErrTooLarge
	}
	l.remaining -= int64(n)
	return n, err
}

// requireUser lê o usuário autenticado; sem usuário responde 401. As rotas
// passam pelo auth.Middleware, então a falha indica erro de configuração.
func requireUser(c *gin.Context) (uuid.UUID, bool) {
	id, ok := auth.UserID(c)
	if !ok {
		writeError(c, http.StatusUnauthorized, "não autenticado")
	}
	return id, ok
}
