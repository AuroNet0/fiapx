package httpapi

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/AuroNet0/fiapx/internal/auth"
)

const readyTimeout = 2 * time.Second

func (h *handlers) healthz(c *gin.Context) {
	c.JSON(http.StatusOK, gin.H{"status": "ok"})
}

func (h *handlers) readyz(c *gin.Context) {
	ctx, cancel := context.WithTimeout(c.Request.Context(), readyTimeout)
	defer cancel()
	for _, chk := range h.checks {
		if err := chk.p.Ping(ctx); err != nil {
			h.log.Warn("readyz: dependência indisponível", "dependency", chk.name, "error", err)
			writeError(c, http.StatusServiceUnavailable, chk.name+" indisponível")
			return
		}
	}
	c.JSON(http.StatusOK, gin.H{"status": "ok"})
}

type credentialsRequest struct {
	Email    string `json:"email"`
	Password string `json:"password"`
}

type userResponse struct {
	ID    string `json:"id"`
	Email string `json:"email"`
}

type tokenResponse struct {
	AccessToken string `json:"access_token"`
	TokenType   string `json:"token_type"`
	ExpiresIn   int64  `json:"expires_in"`
}

func (h *handlers) register(c *gin.Context) {
	var req credentialsRequest
	if !bindJSON(c, &req) {
		return
	}
	user, err := h.auth.Register(c.Request.Context(), req.Email, req.Password)
	switch {
	case err == nil:
		c.JSON(http.StatusCreated, userResponse{ID: user.ID.String(), Email: user.Email})
	case errors.Is(err, auth.ErrInvalidEmail),
		errors.Is(err, auth.ErrPasswordTooShort),
		errors.Is(err, auth.ErrPasswordTooLong):
		writeError(c, http.StatusBadRequest, err.Error())
	case errors.Is(err, auth.ErrEmailTaken):
		writeError(c, http.StatusConflict, err.Error())
	default:
		h.log.Error("falha no cadastro", "error", err)
		writeError(c, http.StatusInternalServerError, msgInternal)
	}
}

func (h *handlers) login(c *gin.Context) {
	var req credentialsRequest
	if !bindJSON(c, &req) {
		return
	}
	if req.Email == "" || req.Password == "" {
		writeError(c, http.StatusBadRequest, "e-mail e senha são obrigatórios")
		return
	}
	token, err := h.auth.Login(c.Request.Context(), req.Email, req.Password)
	switch {
	case err == nil:
		c.JSON(http.StatusOK, tokenResponse{
			AccessToken: token.Value,
			TokenType:   "Bearer",
			ExpiresIn:   int64(token.TTL / time.Second),
		})
	case errors.Is(err, auth.ErrInvalidCredentials):
		writeError(c, http.StatusUnauthorized, err.Error())
	default:
		h.log.Error("falha no login", "error", err)
		writeError(c, http.StatusInternalServerError, msgInternal)
	}
}

func (h *handlers) me(c *gin.Context) {
	id, ok := auth.UserID(c)
	if !ok {
		// Não deveria acontecer: a rota passa pelo middleware.
		writeError(c, http.StatusUnauthorized, "não autenticado")
		return
	}
	email, _ := auth.Email(c)
	c.JSON(http.StatusOK, userResponse{ID: id.String(), Email: email})
}
