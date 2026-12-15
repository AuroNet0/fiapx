package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"github.com/prometheus/client_golang/prometheus"

	"github.com/AuroNet0/fiapx/internal/auth"
	"github.com/AuroNet0/fiapx/internal/observability"
)

type fakeAuth struct {
	registerUser auth.User
	registerErr  error
	loginToken   auth.Token
	loginErr     error
	gotEmail     string
	gotPassword  string
}

func (f *fakeAuth) Register(_ context.Context, email, password string) (auth.User, error) {
	f.gotEmail, f.gotPassword = email, password
	return f.registerUser, f.registerErr
}

func (f *fakeAuth) Login(_ context.Context, email, password string) (auth.Token, error) {
	f.gotEmail, f.gotPassword = email, password
	return f.loginToken, f.loginErr
}

type fakeValidator struct {
	claims auth.Claims
	err    error
}

func (f fakeValidator) Validate(string) (auth.Claims, error) { return f.claims, f.err }

type fakePinger struct{ err error }

func (f fakePinger) Ping(context.Context) error { return f.err }

type testEnv struct {
	router *gin.Engine
	auth   *fakeAuth
	videos *fakeVideos
	logs   *bytes.Buffer
	reg    *prometheus.Registry
}

// newEnvDeps monta o roteador com fakes; mutate ajusta as dependências.
func newEnvDeps(t *testing.T, mutate func(*Deps)) testEnv {
	t.Helper()
	logs := &bytes.Buffer{}
	reg := prometheus.NewRegistry()
	d := Deps{
		Log:            slog.New(slog.NewJSONHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug})),
		Auth:           &fakeAuth{},
		Validator:      fakeValidator{err: auth.ErrInvalidToken},
		Videos:         &fakeVideos{},
		DB:             fakePinger{},
		Queue:          fakePinger{},
		MaxUploadBytes: 1 << 20,
		UploadTimeout:  time.Minute,
		Metrics:        observability.NewAPIMetrics(reg),
		MetricsHandler: observability.MetricsHandler(reg),
	}
	if mutate != nil {
		mutate(&d)
	}
	r, err := NewRouter(d)
	if err != nil {
		t.Fatal(err)
	}
	a, _ := d.Auth.(*fakeAuth)
	v, _ := d.Videos.(*fakeVideos)
	return testEnv{router: r, auth: a, videos: v, logs: logs, reg: reg}
}

func newEnv(t *testing.T, a *fakeAuth, v fakeValidator, db fakePinger) testEnv {
	t.Helper()
	return newEnvDeps(t, func(d *Deps) { d.Auth, d.Validator, d.DB = a, v, db })
}

func defaultEnv(t *testing.T) testEnv {
	return newEnv(t, &fakeAuth{}, fakeValidator{err: auth.ErrInvalidToken}, fakePinger{})
}

func (e testEnv) do(method, path, body string, headers map[string]string) *httptest.ResponseRecorder {
	var r io.Reader
	if body != "" {
		r = strings.NewReader(body)
	}
	req := httptest.NewRequest(method, path, r)
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	w := httptest.NewRecorder()
	e.router.ServeHTTP(w, req)
	return w
}

func decode(t *testing.T, w *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &m); err != nil {
		t.Fatalf("resposta não é JSON: %v (%q)", err, w.Body.String())
	}
	return m
}

func assertError(t *testing.T, w *httptest.ResponseRecorder, status int) {
	t.Helper()
	if w.Code != status {
		t.Fatalf("status = %d, esperado %d (corpo %s)", w.Code, status, w.Body)
	}
	body := decode(t, w)
	if msg, _ := body["error"].(string); msg == "" || len(body) != 1 {
		t.Errorf("corpo deveria ser só {\"error\": ...}: %v", body)
	}
}

func TestNewRouterValidation(t *testing.T) {
	if _, err := NewRouter(Deps{}); err == nil {
		t.Error("NewRouter() sem dependências deveria falhar")
	}
	ok := Deps{
		Log: slog.Default(), Auth: &fakeAuth{}, Validator: fakeValidator{}, Videos: &fakeVideos{},
		DB: fakePinger{}, Queue: fakePinger{}, MaxUploadBytes: 1, UploadTimeout: time.Second,
		Metrics: observability.NewAPIMetrics(prometheus.NewRegistry()), MetricsHandler: http.NotFoundHandler(),
	}
	noLimit := ok
	noLimit.MaxUploadBytes = 0
	if _, err := NewRouter(noLimit); err == nil {
		t.Error("MaxUploadBytes zero deveria falhar")
	}
	noTimeout := ok
	noTimeout.UploadTimeout = 0
	if _, err := NewRouter(noTimeout); err == nil {
		t.Error("UploadTimeout zero deveria falhar")
	}
	if _, err := NewRouter(ok); err != nil {
		t.Errorf("dependências completas: %v", err)
	}
}

func TestHealthz(t *testing.T) {
	w := defaultEnv(t).do(http.MethodGet, "/healthz", "", nil)
	if w.Code != http.StatusOK {
		t.Errorf("status = %d", w.Code)
	}
}

func TestReadyz(t *testing.T) {
	if w := defaultEnv(t).do(http.MethodGet, "/readyz", "", nil); w.Code != http.StatusOK {
		t.Errorf("banco ok: status = %d", w.Code)
	}
	env := newEnv(t, &fakeAuth{}, fakeValidator{}, fakePinger{err: errors.New("conexão recusada")})
	w := env.do(http.MethodGet, "/readyz", "", nil)
	assertError(t, w, http.StatusServiceUnavailable)
	if strings.Contains(w.Body.String(), "conexão recusada") {
		t.Error("detalhe do erro não deveria ir para o cliente")
	}
}

func TestRegister(t *testing.T) {
	id := uuid.New()
	tests := []struct {
		name   string
		err    error
		status int
	}{
		{"sucesso", nil, http.StatusCreated},
		{"e-mail inválido", auth.ErrInvalidEmail, http.StatusBadRequest},
		{"senha curta", auth.ErrPasswordTooShort, http.StatusBadRequest},
		{"senha longa", auth.ErrPasswordTooLong, http.StatusBadRequest},
		{"e-mail repetido", auth.ErrEmailTaken, http.StatusConflict},
		{"erro interno", errors.New("pq: conexão perdida com 10.0.0.5"), http.StatusInternalServerError},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			a := &fakeAuth{registerUser: auth.User{ID: id, Email: "a@b.com"}, registerErr: tt.err}
			env := newEnv(t, a, fakeValidator{}, fakePinger{})

			w := env.do(http.MethodPost, "/auth/register", `{"email":"a@b.com","password":"12345678"}`, nil)

			if a.gotEmail != "a@b.com" || a.gotPassword != "12345678" {
				t.Errorf("serviço recebeu %q/%q", a.gotEmail, a.gotPassword)
			}
			if tt.err != nil {
				assertError(t, w, tt.status)
				if strings.Contains(w.Body.String(), "10.0.0.5") {
					t.Error("detalhe interno vazou para o cliente")
				}
				return
			}
			if w.Code != http.StatusCreated {
				t.Fatalf("status = %d", w.Code)
			}
			body := decode(t, w)
			if body["id"] != id.String() || body["email"] != "a@b.com" || len(body) != 2 {
				t.Errorf("corpo = %v", body)
			}
		})
	}
}

func TestLogin(t *testing.T) {
	tests := []struct {
		name   string
		body   string
		err    error
		status int
	}{
		{"sucesso", `{"email":"a@b.com","password":"12345678"}`, nil, http.StatusOK},
		{"credenciais inválidas", `{"email":"a@b.com","password":"errada"}`, auth.ErrInvalidCredentials, http.StatusUnauthorized},
		{"erro interno", `{"email":"a@b.com","password":"12345678"}`, errors.New("banco fora"), http.StatusInternalServerError},
		{"sem senha", `{"email":"a@b.com"}`, nil, http.StatusBadRequest},
		{"sem e-mail", `{"password":"12345678"}`, nil, http.StatusBadRequest},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			a := &fakeAuth{loginToken: auth.Token{Value: "jwt.token.aqui", TTL: 24 * time.Hour}, loginErr: tt.err}
			w := newEnv(t, a, fakeValidator{}, fakePinger{}).do(http.MethodPost, "/auth/login", tt.body, nil)

			if tt.status != http.StatusOK {
				assertError(t, w, tt.status)
				return
			}
			if w.Code != http.StatusOK {
				t.Fatalf("status = %d", w.Code)
			}
			body := decode(t, w)
			if body["access_token"] != "jwt.token.aqui" || body["token_type"] != "Bearer" || body["expires_in"] != float64(86400) {
				t.Errorf("corpo = %v", body)
			}
		})
	}
}

func TestJSONValidation(t *testing.T) {
	big := `{"email":"` + strings.Repeat("a", maxJSONBody) + `","password":"x"}`
	tests := []struct {
		name   string
		body   string
		status int
	}{
		{"JSON malformado", `{"email":`, http.StatusBadRequest},
		{"campo desconhecido", `{"email":"a@b.com","password":"12345678","admin":true}`, http.StatusBadRequest},
		{"dois objetos", `{"email":"a@b.com","password":"12345678"}{}`, http.StatusBadRequest},
		{"tipo errado", `{"email":1,"password":"12345678"}`, http.StatusBadRequest},
		{"corpo vazio", ``, http.StatusBadRequest},
		{"maior que 1 MB", big, http.StatusRequestEntityTooLarge},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			env := defaultEnv(t)
			w := env.do(http.MethodPost, "/auth/register", tt.body, nil)
			assertError(t, w, tt.status)
			if env.auth.gotEmail != "" {
				t.Error("serviço não deveria ser chamado")
			}
		})
	}
}

func TestMe(t *testing.T) {
	id := uuid.New()
	env := newEnv(t, &fakeAuth{}, fakeValidator{claims: auth.Claims{UserID: id, Email: "a@b.com"}}, fakePinger{})

	assertError(t, env.do(http.MethodGet, "/me", "", nil), http.StatusUnauthorized)

	w := env.do(http.MethodGet, "/me", "", map[string]string{"Authorization": "Bearer abc"})
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d", w.Code)
	}
	body := decode(t, w)
	if body["id"] != id.String() || body["email"] != "a@b.com" {
		t.Errorf("corpo = %v", body)
	}

	invalid := newEnv(t, &fakeAuth{}, fakeValidator{err: auth.ErrInvalidToken}, fakePinger{})
	assertError(t, invalid.do(http.MethodGet, "/me", "", map[string]string{"Authorization": "Bearer abc"}), http.StatusUnauthorized)
}

func TestNotFoundAndMethodNotAllowed(t *testing.T) {
	env := defaultEnv(t)
	assertError(t, env.do(http.MethodGet, "/nao-existe", "", nil), http.StatusNotFound)
	assertError(t, env.do(http.MethodGet, "/auth/login", "", nil), http.StatusMethodNotAllowed)
}

func TestNoCORSHeaders(t *testing.T) {
	w := defaultEnv(t).do(http.MethodGet, "/healthz", "", map[string]string{"Origin": "https://evil.example"})
	if w.Header().Get("Access-Control-Allow-Origin") != "" {
		t.Error("a api não deveria responder cabeçalhos CORS")
	}
}

func TestLogsNeverContainSecrets(t *testing.T) {
	const password = "minha-senha-secreta"
	const token = "eyJhbGciOiJIUzI1NiJ9.segredo.assinatura"
	a := &fakeAuth{loginToken: auth.Token{Value: token, TTL: time.Hour}}
	env := newEnv(t, a, fakeValidator{err: auth.ErrInvalidToken}, fakePinger{})

	env.do(http.MethodPost, "/auth/register?password="+password, `{"email":"a@b.com","password":"`+password+`"}`, nil)
	env.do(http.MethodPost, "/auth/login", `{"email":"a@b.com","password":"`+password+`"}`, nil)
	env.do(http.MethodGet, "/me", "", map[string]string{"Authorization": "Bearer " + token})

	logs := env.logs.String()
	if strings.Contains(logs, password) || strings.Contains(logs, token) {
		t.Fatalf("logs contêm senha ou token:\n%s", logs)
	}
	for _, want := range []string{`"route":"/auth/register"`, `"route":"/auth/login"`, `"route":"/me"`, `"status":401`, `"method":"POST"`, `"duration_ms"`} {
		if !strings.Contains(logs, want) {
			t.Errorf("logs deveriam conter %s:\n%s", want, logs)
		}
	}
}

func TestRequestLogLevels(t *testing.T) {
	env := newEnv(t, &fakeAuth{}, fakeValidator{claims: auth.Claims{UserID: testUser, Email: "a@b.com"}}, fakePinger{err: errors.New("x")})
	env.do(http.MethodGet, "/healthz", "", nil) // fora do log (healthcheck do compose)
	env.do(http.MethodGet, "/me", "", map[string]string{"Authorization": "Bearer x"})
	env.do(http.MethodGet, "/nao-existe", "", nil)
	env.do(http.MethodGet, "/readyz", "", nil)

	var levels []string
	for _, line := range strings.Split(strings.TrimSpace(env.logs.String()), "\n") {
		var m map[string]any
		if err := json.Unmarshal([]byte(line), &m); err != nil {
			t.Fatalf("linha de log não é JSON: %q", line)
		}
		if m["msg"] == "requisição HTTP" {
			levels = append(levels, m["level"].(string)+":"+m["route"].(string))
		}
	}
	want := []string{"INFO:/me", "WARN:(sem rota)", "ERROR:/readyz"}
	if strings.Join(levels, ",") != strings.Join(want, ",") {
		t.Errorf("níveis = %v, esperado %v", levels, want)
	}
}

func TestRecovery(t *testing.T) {
	logs := &bytes.Buffer{}
	log := slog.New(slog.NewJSONHandler(logs, nil))
	r := gin.New()
	r.Use(requestLogger(log), recovery(log))
	r.GET("/panic", func(*gin.Context) { panic("detalhe interno do panic") })

	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/panic", nil))

	assertError(t, w, http.StatusInternalServerError)
	if strings.Contains(w.Body.String(), "detalhe interno") {
		t.Error("detalhe do panic vazou para o cliente")
	}
	if !strings.Contains(logs.String(), "detalhe interno do panic") || !strings.Contains(logs.String(), `"status":500`) {
		t.Errorf("panic deveria ser registrado no log:\n%s", logs)
	}
}

// As rotas protegidas passam pelo auth.Middleware; sem usuário no contexto
// (erro de configuração) os handlers respondem 401 em vez de seguir.
func TestHandlersWithoutAuthenticatedUser(t *testing.T) {
	gin.SetMode(gin.TestMode)
	h := &handlers{}
	for name, fn := range map[string]func(*gin.Context){
		"me": h.me,
		"requireUser": func(c *gin.Context) {
			if _, ok := requireUser(c); ok {
				t.Error("requireUser sem usuário deveria falhar")
			}
		},
	} {
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest(http.MethodGet, "/", nil)
		fn(c)
		if w.Code != http.StatusUnauthorized {
			t.Errorf("%s: status = %d, esperado 401", name, w.Code)
		}
	}
}
