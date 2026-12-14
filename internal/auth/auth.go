// Package auth cuida do cadastro e login de usuários (senhas com bcrypt), da
// emissão/validação de tokens JWT e do middleware que protege as rotas.
package auth

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
)

// User é um usuário da aplicação.
type User struct {
	ID           uuid.UUID
	Email        string
	PasswordHash string
	CreatedAt    time.Time
}

// Erros de domínio. Os handlers HTTP os traduzem em respostas.
var (
	ErrInvalidEmail       = errors.New("e-mail inválido")
	ErrPasswordTooShort   = errors.New("a senha deve ter no mínimo 8 caracteres")
	ErrPasswordTooLong    = errors.New("a senha deve ter no máximo 72 bytes")
	ErrEmailTaken         = errors.New("e-mail já cadastrado")
	ErrUserNotFound       = errors.New("usuário não encontrado")
	ErrInvalidCredentials = errors.New("e-mail ou senha inválidos")
	ErrInvalidToken       = errors.New("token inválido ou expirado")
)

// UserStore persiste usuários. Create devolve ErrEmailTaken se o e-mail já
// existir; GetByEmail devolve ErrUserNotFound se não houver usuário.
type UserStore interface {
	Create(ctx context.Context, email, passwordHash string) (User, error)
	GetByEmail(ctx context.Context, email string) (User, error)
}

// TokenIssuer emite tokens de acesso para um usuário autenticado.
type TokenIssuer interface {
	Issue(user User) (Token, error)
}

// Token é um token de acesso emitido.
type Token struct {
	Value     string
	ExpiresAt time.Time
	TTL       time.Duration
}
