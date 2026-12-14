package auth

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
)

type fakeValidator struct {
	claims Claims
	err    error
	got    string
}

func (f *fakeValidator) Validate(token string) (Claims, error) {
	f.got = token
	return f.claims, f.err
}

func init() { gin.SetMode(gin.TestMode) }

func newProtectedRouter(v TokenValidator) *gin.Engine {
	r := gin.New()
	r.GET("/p", Middleware(v), func(c *gin.Context) {
		id, okID := UserID(c)
		email, okEmail := Email(c)
		if !okID || !okEmail {
			c.Status(http.StatusTeapot)
			return
		}
		c.JSON(http.StatusOK, gin.H{"id": id.String(), "email": email})
	})
	return r
}

func TestMiddlewareValidToken(t *testing.T) {
	id := uuid.New()
	v := &fakeValidator{claims: Claims{UserID: id, Email: "a@b.com"}}
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/p", nil)
	req.Header.Set("Authorization", "bearer   tok123 ")

	newProtectedRouter(v).ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, corpo = %s", w.Code, w.Body)
	}
	if v.got != "tok123" {
		t.Errorf("token repassado = %q", v.got)
	}
	var body map[string]string
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body["id"] != id.String() || body["email"] != "a@b.com" {
		t.Errorf("contexto = %v", body)
	}
}

func TestMiddlewareRejects(t *testing.T) {
	tests := []struct {
		name   string
		header string
		err    error
	}{
		{"sem cabeçalho", "", nil},
		{"esquema errado", "Basic abc", nil},
		{"bearer sem token", "Bearer ", nil},
		{"só o token", "tok123", nil},
		{"token inválido", "Bearer tok123", ErrInvalidToken},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			v := &fakeValidator{err: tt.err, claims: Claims{UserID: uuid.New()}}
			if tt.err == nil {
				v.err = errors.New("não deveria ser chamado")
			}
			w := httptest.NewRecorder()
			req := httptest.NewRequest(http.MethodGet, "/p", nil)
			if tt.header != "" {
				req.Header.Set("Authorization", tt.header)
			}

			newProtectedRouter(v).ServeHTTP(w, req)

			if w.Code != http.StatusUnauthorized {
				t.Fatalf("status = %d, esperado 401", w.Code)
			}
			if w.Header().Get("WWW-Authenticate") == "" {
				t.Error("faltou o cabeçalho WWW-Authenticate")
			}
			var body map[string]string
			if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil || body["error"] == "" {
				t.Errorf("corpo deveria ser {\"error\": ...}: %s", w.Body)
			}
		})
	}
}

func TestContextHelpersWithoutMiddleware(t *testing.T) {
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	if _, ok := UserID(c); ok {
		t.Error("UserID() sem middleware deveria retornar false")
	}
	if _, ok := Email(c); ok {
		t.Error("Email() sem middleware deveria retornar false")
	}
	c.Set(ctxUserID, "não-é-uuid")
	if _, ok := UserID(c); ok {
		t.Error("UserID() com tipo errado deveria retornar false")
	}
}
