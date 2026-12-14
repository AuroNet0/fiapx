package auth

import (
	"context"
	"errors"
	"fmt"
	"net/mail"
	"strings"
	"unicode/utf8"

	"golang.org/x/crypto/bcrypt"
)

const (
	minPasswordRunes = 8
	maxPasswordBytes = 72 // limite do bcrypt
	maxEmailLength   = 254
)

// Service implementa os casos de uso de cadastro e login.
type Service struct {
	users      UserStore
	tokens     TokenIssuer
	bcryptCost int
	// dummyHash é usado quando o e-mail não existe, para que o login leve
	// aproximadamente o mesmo tempo nos dois casos de falha.
	dummyHash []byte
}

// NewService cria o serviço. bcryptCost <= 0 usa bcrypt.DefaultCost.
func NewService(users UserStore, tokens TokenIssuer, bcryptCost int) (*Service, error) {
	if users == nil || tokens == nil {
		return nil, errors.New("auth: dependências nulas")
	}
	if bcryptCost <= 0 {
		bcryptCost = bcrypt.DefaultCost
	}
	dummy, err := bcrypt.GenerateFromPassword([]byte("senha-inexistente"), bcryptCost)
	if err != nil {
		return nil, fmt.Errorf("auth: gerar hash de referência: %w", err)
	}
	return &Service{users: users, tokens: tokens, bcryptCost: bcryptCost, dummyHash: dummy}, nil
}

// Register cadastra um usuário.
func (s *Service) Register(ctx context.Context, email, password string) (User, error) {
	email, err := NormalizeEmail(email)
	if err != nil {
		return User{}, err
	}
	if err := validatePassword(password); err != nil {
		return User{}, err
	}

	hash, err := bcrypt.GenerateFromPassword([]byte(password), s.bcryptCost)
	if err != nil {
		return User{}, fmt.Errorf("gerar hash da senha: %w", err)
	}

	user, err := s.users.Create(ctx, email, string(hash))
	if err != nil {
		if errors.Is(err, ErrEmailTaken) {
			return User{}, ErrEmailTaken
		}
		return User{}, fmt.Errorf("criar usuário: %w", err)
	}
	return user, nil
}

// Login valida as credenciais e emite um token. Devolve ErrInvalidCredentials
// tanto para e-mail inexistente quanto para senha errada.
func (s *Service) Login(ctx context.Context, email, password string) (Token, error) {
	email, err := NormalizeEmail(email)
	if err != nil {
		return Token{}, ErrInvalidCredentials
	}

	user, err := s.users.GetByEmail(ctx, email)
	if err != nil {
		if errors.Is(err, ErrUserNotFound) {
			// Compara mesmo assim, para não revelar pelo tempo de resposta
			// que o e-mail não existe. O resultado é ignorado de propósito.
			_ = bcrypt.CompareHashAndPassword(s.dummyHash, []byte(password))
			return Token{}, ErrInvalidCredentials
		}
		return Token{}, fmt.Errorf("buscar usuário: %w", err)
	}

	if err := bcrypt.CompareHashAndPassword([]byte(user.PasswordHash), []byte(password)); err != nil {
		if errors.Is(err, bcrypt.ErrMismatchedHashAndPassword) {
			return Token{}, ErrInvalidCredentials
		}
		return Token{}, fmt.Errorf("comparar senha: %w", err)
	}

	token, err := s.tokens.Issue(user)
	if err != nil {
		return Token{}, fmt.Errorf("emitir token: %w", err)
	}
	return token, nil
}

// NormalizeEmail remove espaços, converte para minúsculas e valida o formato.
func NormalizeEmail(email string) (string, error) {
	email = strings.ToLower(strings.TrimSpace(email))
	if email == "" || len(email) > maxEmailLength {
		return "", ErrInvalidEmail
	}
	addr, err := mail.ParseAddress(email)
	// ParseAddress aceita "Nome <a@b>"; exigimos só o endereço.
	if err != nil || addr.Address != email {
		return "", ErrInvalidEmail
	}
	local, domain, ok := strings.Cut(email, "@")
	if !ok || local == "" || !strings.Contains(domain, ".") || strings.HasPrefix(domain, ".") || strings.HasSuffix(domain, ".") {
		return "", ErrInvalidEmail
	}
	return email, nil
}

func validatePassword(password string) error {
	if utf8.RuneCountInString(password) < minPasswordRunes {
		return ErrPasswordTooShort
	}
	if len(password) > maxPasswordBytes {
		return ErrPasswordTooLong
	}
	return nil
}
