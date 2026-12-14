package auth

import (
	"errors"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
)

const testSecret = "segredo-de-teste"

var fixedNow = time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)

func newTestJWT(t *testing.T, now time.Time) *JWTManager {
	t.Helper()
	m, err := NewJWTManager(testSecret, time.Hour, func() time.Time { return now })
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func signRaw(t *testing.T, method jwt.SigningMethod, key any, claims jwt.Claims) string {
	t.Helper()
	s, err := jwt.NewWithClaims(method, claims).SignedString(key)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func validClaims(id uuid.UUID) jwtClaims {
	return jwtClaims{
		Email: "a@b.com",
		RegisteredClaims: jwt.RegisteredClaims{
			Subject:   id.String(),
			Issuer:    Issuer,
			IssuedAt:  jwt.NewNumericDate(fixedNow),
			ExpiresAt: jwt.NewNumericDate(fixedNow.Add(time.Hour)),
		},
	}
}

func TestNewJWTManagerValidation(t *testing.T) {
	if _, err := NewJWTManager("", time.Hour, nil); err == nil {
		t.Error("segredo vazio deveria falhar")
	}
	if _, err := NewJWTManager("x", 0, nil); err == nil {
		t.Error("ttl zero deveria falhar")
	}
	m, err := NewJWTManager("x", time.Hour, nil)
	if err != nil || m.now == nil {
		t.Errorf("relógio padrão não configurado (err = %v)", err)
	}
}

func TestIssueAndValidate(t *testing.T) {
	m := newTestJWT(t, fixedNow)
	user := User{ID: uuid.New(), Email: "a@b.com"}

	tok, err := m.Issue(user)
	if err != nil {
		t.Fatalf("Issue() erro inesperado: %v", err)
	}
	if !tok.ExpiresAt.Equal(fixedNow.Add(time.Hour)) || tok.TTL != time.Hour {
		t.Errorf("expiração = %v, ttl = %v", tok.ExpiresAt, tok.TTL)
	}

	claims, err := m.Validate(tok.Value)
	if err != nil {
		t.Fatalf("Validate() erro inesperado: %v", err)
	}
	if claims.UserID != user.ID || claims.Email != user.Email {
		t.Errorf("claims = %+v", claims)
	}

	// Confere as claims registradas no token.
	parsed, _, err := jwt.NewParser().ParseUnverified(tok.Value, &jwtClaims{})
	if err != nil {
		t.Fatal(err)
	}
	rc := parsed.Claims.(*jwtClaims)
	if parsed.Method.Alg() != "HS256" || rc.Issuer != "fiapx" || rc.Subject != user.ID.String() ||
		!rc.IssuedAt.Equal(fixedNow) || !rc.ExpiresAt.Equal(fixedNow.Add(time.Hour)) {
		t.Errorf("claims registradas inesperadas: alg=%s %+v", parsed.Method.Alg(), rc.RegisteredClaims)
	}
}

func TestIssueWithoutID(t *testing.T) {
	if _, err := newTestJWT(t, fixedNow).Issue(User{Email: "a@b.com"}); err == nil {
		t.Error("Issue() sem id deveria falhar")
	}
}

func TestValidateRejects(t *testing.T) {
	id := uuid.New()
	m := newTestJWT(t, fixedNow)

	expired := validClaims(id)
	expired.IssuedAt = jwt.NewNumericDate(fixedNow.Add(-2 * time.Hour))
	expired.ExpiresAt = jwt.NewNumericDate(fixedNow.Add(-time.Hour))

	wrongIssuer := validClaims(id)
	wrongIssuer.Issuer = "outro"

	noExp := validClaims(id)
	noExp.ExpiresAt = nil

	badSub := validClaims(id)
	badSub.Subject = "nao-e-uuid"

	futureIat := validClaims(id)
	futureIat.IssuedAt = jwt.NewNumericDate(fixedNow.Add(time.Hour))

	tests := []struct {
		name  string
		token string
	}{
		{"expirado", signRaw(t, jwt.SigningMethodHS256, []byte(testSecret), expired)},
		{"assinatura errada", signRaw(t, jwt.SigningMethodHS256, []byte("outro-segredo"), validClaims(id))},
		{"algoritmo none", signRaw(t, jwt.SigningMethodNone, jwt.UnsafeAllowNoneSignatureType, validClaims(id))},
		{"algoritmo HS512", signRaw(t, jwt.SigningMethodHS512, []byte(testSecret), validClaims(id))},
		{"emissor errado", signRaw(t, jwt.SigningMethodHS256, []byte(testSecret), wrongIssuer)},
		{"sem expiração", signRaw(t, jwt.SigningMethodHS256, []byte(testSecret), noExp)},
		{"sub inválido", signRaw(t, jwt.SigningMethodHS256, []byte(testSecret), badSub)},
		{"emitido no futuro", signRaw(t, jwt.SigningMethodHS256, []byte(testSecret), futureIat)},
		{"lixo", "abc.def.ghi"},
		{"vazio", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := m.Validate(tt.token)
			if !errors.Is(err, ErrInvalidToken) {
				t.Errorf("erro = %v, esperado ErrInvalidToken", err)
			}
		})
	}
}

func TestValidateExpiresWithClock(t *testing.T) {
	issuer := newTestJWT(t, fixedNow)
	tok, err := issuer.Issue(User{ID: uuid.New(), Email: "a@b.com"})
	if err != nil {
		t.Fatal(err)
	}
	later := newTestJWT(t, fixedNow.Add(time.Hour+time.Second))
	if _, err := later.Validate(tok.Value); !errors.Is(err, ErrInvalidToken) {
		t.Errorf("token deveria estar expirado, erro = %v", err)
	}
}
