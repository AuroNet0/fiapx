package auth

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"golang.org/x/crypto/bcrypt"
)

// fakeStore é um UserStore em memória.
type fakeStore struct {
	users     map[string]User
	createErr error
	getErr    error
}

func newFakeStore() *fakeStore { return &fakeStore{users: map[string]User{}} }

func (f *fakeStore) Create(_ context.Context, email, hash string) (User, error) {
	if f.createErr != nil {
		return User{}, f.createErr
	}
	if _, ok := f.users[email]; ok {
		return User{}, ErrEmailTaken
	}
	u := User{ID: uuid.New(), Email: email, PasswordHash: hash, CreatedAt: time.Now()}
	f.users[email] = u
	return u, nil
}

func (f *fakeStore) GetByEmail(_ context.Context, email string) (User, error) {
	if f.getErr != nil {
		return User{}, f.getErr
	}
	u, ok := f.users[email]
	if !ok {
		return User{}, ErrUserNotFound
	}
	return u, nil
}

type fakeIssuer struct {
	err    error
	issued []User
}

func (f *fakeIssuer) Issue(u User) (Token, error) {
	if f.err != nil {
		return Token{}, f.err
	}
	f.issued = append(f.issued, u)
	return Token{Value: "token-" + u.Email, TTL: time.Hour}, nil
}

func newTestService(t *testing.T, store UserStore, issuer TokenIssuer) *Service {
	t.Helper()
	s, err := NewService(store, issuer, bcrypt.MinCost)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestNewServiceValidation(t *testing.T) {
	if _, err := NewService(nil, &fakeIssuer{}, 0); err == nil {
		t.Error("store nil deveria falhar")
	}
	if _, err := NewService(newFakeStore(), nil, 0); err == nil {
		t.Error("issuer nil deveria falhar")
	}
	s, err := NewService(newFakeStore(), &fakeIssuer{}, 0)
	if err != nil || s.bcryptCost != bcrypt.DefaultCost {
		t.Errorf("custo padrão = %d, err = %v", s.bcryptCost, err)
	}
	if _, err := NewService(newFakeStore(), &fakeIssuer{}, bcrypt.MaxCost+1); err == nil {
		t.Error("custo bcrypt inválido deveria falhar")
	}
}

func TestRegisterSuccess(t *testing.T) {
	store := newFakeStore()
	s := newTestService(t, store, &fakeIssuer{})

	u, err := s.Register(context.Background(), "  Maria@Example.COM ", "senha-forte")
	if err != nil {
		t.Fatalf("Register() erro inesperado: %v", err)
	}
	if u.Email != "maria@example.com" {
		t.Errorf("e-mail não normalizado: %q", u.Email)
	}
	if u.ID == uuid.Nil {
		t.Error("usuário sem id")
	}
	stored := store.users["maria@example.com"]
	if stored.PasswordHash == "senha-forte" {
		t.Fatal("senha guardada em texto puro")
	}
	if err := bcrypt.CompareHashAndPassword([]byte(stored.PasswordHash), []byte("senha-forte")); err != nil {
		t.Errorf("hash bcrypt não confere com a senha: %v", err)
	}
}

func TestRegisterDuplicateEmail(t *testing.T) {
	s := newTestService(t, newFakeStore(), &fakeIssuer{})
	if _, err := s.Register(context.Background(), "a@b.com", "12345678"); err != nil {
		t.Fatal(err)
	}
	_, err := s.Register(context.Background(), "A@B.com", "outra-senha")
	if !errors.Is(err, ErrEmailTaken) {
		t.Errorf("erro = %v, esperado ErrEmailTaken", err)
	}
}

func TestRegisterValidation(t *testing.T) {
	tests := []struct {
		name, email, password string
		want                  error
	}{
		{"e-mail vazio", "", "12345678", ErrInvalidEmail},
		{"sem arroba", "maria.example.com", "12345678", ErrInvalidEmail},
		{"sem domínio", "maria@", "12345678", ErrInvalidEmail},
		{"domínio sem ponto", "maria@localhost", "12345678", ErrInvalidEmail},
		{"com nome", "Maria <maria@example.com>", "12345678", ErrInvalidEmail},
		{"com espaço", "ma ria@example.com", "12345678", ErrInvalidEmail},
		{"muito longo", strings.Repeat("a", 250) + "@x.com", "12345678", ErrInvalidEmail},
		{"senha curta", "maria@example.com", "1234567", ErrPasswordTooShort},
		{"senha curta multibyte", "maria@example.com", "ááááááá", ErrPasswordTooShort},
		{"senha longa", "maria@example.com", strings.Repeat("x", 73), ErrPasswordTooLong},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			store := newFakeStore()
			s := newTestService(t, store, &fakeIssuer{})
			_, err := s.Register(context.Background(), tt.email, tt.password)
			if !errors.Is(err, tt.want) {
				t.Errorf("erro = %v, esperado %v", err, tt.want)
			}
			if len(store.users) != 0 {
				t.Error("nenhum usuário deveria ter sido criado")
			}
		})
	}
}

func TestRegisterStoreError(t *testing.T) {
	store := newFakeStore()
	store.createErr = errors.New("conexão perdida")
	s := newTestService(t, store, &fakeIssuer{})

	_, err := s.Register(context.Background(), "a@b.com", "12345678")
	if err == nil || errors.Is(err, ErrEmailTaken) {
		t.Errorf("erro = %v, esperado erro genérico de infraestrutura", err)
	}
}

func TestLoginSuccess(t *testing.T) {
	issuer := &fakeIssuer{}
	s := newTestService(t, newFakeStore(), issuer)
	if _, err := s.Register(context.Background(), "maria@example.com", "senha-forte"); err != nil {
		t.Fatal(err)
	}

	tok, err := s.Login(context.Background(), " MARIA@example.com", "senha-forte")
	if err != nil {
		t.Fatalf("Login() erro inesperado: %v", err)
	}
	if tok.Value != "token-maria@example.com" {
		t.Errorf("token = %q", tok.Value)
	}
	if len(issuer.issued) != 1 || issuer.issued[0].Email != "maria@example.com" {
		t.Errorf("token emitido para %+v", issuer.issued)
	}
}

func TestLoginInvalidCredentials(t *testing.T) {
	s := newTestService(t, newFakeStore(), &fakeIssuer{})
	if _, err := s.Register(context.Background(), "maria@example.com", "senha-forte"); err != nil {
		t.Fatal(err)
	}

	tests := []struct{ name, email, password string }{
		{"senha errada", "maria@example.com", "senha-errada"},
		{"e-mail inexistente", "joao@example.com", "senha-forte"},
		{"e-mail mal formado", "nao-e-email", "senha-forte"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := s.Login(context.Background(), tt.email, tt.password)
			if !errors.Is(err, ErrInvalidCredentials) {
				t.Errorf("erro = %v, esperado ErrInvalidCredentials", err)
			}
			// A mensagem é a mesma nos dois casos: não revela se o e-mail existe.
			if err.Error() != ErrInvalidCredentials.Error() {
				t.Errorf("mensagem = %q, esperada %q", err.Error(), ErrInvalidCredentials.Error())
			}
		})
	}
}

func TestLoginInfrastructureErrors(t *testing.T) {
	t.Run("falha no store", func(t *testing.T) {
		store := newFakeStore()
		store.getErr = errors.New("banco fora")
		s := newTestService(t, store, &fakeIssuer{})
		_, err := s.Login(context.Background(), "a@b.com", "12345678")
		if err == nil || errors.Is(err, ErrInvalidCredentials) {
			t.Errorf("erro = %v, esperado erro de infraestrutura", err)
		}
	})
	t.Run("hash corrompido", func(t *testing.T) {
		store := newFakeStore()
		store.users["a@b.com"] = User{ID: uuid.New(), Email: "a@b.com", PasswordHash: "não-é-bcrypt"}
		s := newTestService(t, store, &fakeIssuer{})
		_, err := s.Login(context.Background(), "a@b.com", "12345678")
		if err == nil || errors.Is(err, ErrInvalidCredentials) {
			t.Errorf("erro = %v, esperado erro de infraestrutura", err)
		}
	})
	t.Run("falha ao emitir token", func(t *testing.T) {
		s := newTestService(t, newFakeStore(), &fakeIssuer{err: errors.New("falhou")})
		if _, err := s.Register(context.Background(), "a@b.com", "12345678"); err != nil {
			t.Fatal(err)
		}
		if _, err := s.Login(context.Background(), "a@b.com", "12345678"); err == nil {
			t.Error("deveria falhar quando o token não pode ser emitido")
		}
	})
}
