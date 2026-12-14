package auth

import (
	"errors"
	"fmt"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
)

// Issuer é o valor da claim "iss" dos tokens.
const Issuer = "fiapx"

// Claims são as informações extraídas de um token válido.
type Claims struct {
	UserID uuid.UUID
	Email  string
}

type jwtClaims struct {
	Email string `json:"email"`
	jwt.RegisteredClaims
}

// JWTManager emite e valida tokens JWT assinados com HS256.
type JWTManager struct {
	secret []byte
	ttl    time.Duration
	now    func() time.Time
}

var _ TokenIssuer = (*JWTManager)(nil)

// NewJWTManager cria o gerenciador. now pode ser nil (usa time.Now).
func NewJWTManager(secret string, ttl time.Duration, now func() time.Time) (*JWTManager, error) {
	if secret == "" {
		return nil, errors.New("auth: segredo JWT vazio")
	}
	if ttl <= 0 {
		return nil, fmt.Errorf("auth: duração do token deve ser maior que zero: %s", ttl)
	}
	if now == nil {
		now = time.Now
	}
	return &JWTManager{secret: []byte(secret), ttl: ttl, now: now}, nil
}

// Issue emite um token para o usuário.
func (m *JWTManager) Issue(user User) (Token, error) {
	if user.ID == uuid.Nil {
		return Token{}, errors.New("auth: usuário sem id")
	}
	now := m.now()
	exp := now.Add(m.ttl)
	claims := jwtClaims{
		Email: user.Email,
		RegisteredClaims: jwt.RegisteredClaims{
			Subject:   user.ID.String(),
			Issuer:    Issuer,
			IssuedAt:  jwt.NewNumericDate(now),
			ExpiresAt: jwt.NewNumericDate(exp),
		},
	}
	signed, err := jwt.NewWithClaims(jwt.SigningMethodHS256, claims).SignedString(m.secret)
	if err != nil {
		return Token{}, fmt.Errorf("assinar token: %w", err)
	}
	return Token{Value: signed, ExpiresAt: exp, TTL: m.ttl}, nil
}

// Validate verifica assinatura (apenas HS256), emissor e expiração. Qualquer
// falha resulta em ErrInvalidToken; o motivo detalhado vai encadeado.
func (m *JWTManager) Validate(token string) (Claims, error) {
	var claims jwtClaims
	_, err := jwt.ParseWithClaims(token, &claims,
		func(*jwt.Token) (any, error) { return m.secret, nil },
		jwt.WithValidMethods([]string{jwt.SigningMethodHS256.Alg()}),
		jwt.WithIssuer(Issuer),
		jwt.WithExpirationRequired(),
		jwt.WithIssuedAt(),
		jwt.WithTimeFunc(m.now),
	)
	if err != nil {
		return Claims{}, fmt.Errorf("%w: %v", ErrInvalidToken, err)
	}

	id, err := uuid.Parse(claims.Subject)
	if err != nil || id == uuid.Nil {
		return Claims{}, fmt.Errorf("%w: claim sub inválida", ErrInvalidToken)
	}
	return Claims{UserID: id, Email: claims.Email}, nil
}
