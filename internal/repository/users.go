package repository

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/AuroNet0/fiapx/internal/auth"
)

// UserRepository persiste usuários na tabela users.
type UserRepository struct {
	pool *pgxpool.Pool
}

var _ auth.UserStore = (*UserRepository)(nil)

// NewUserRepository cria o repositório.
func NewUserRepository(pool *pgxpool.Pool) *UserRepository {
	return &UserRepository{pool: pool}
}

// Create insere um usuário. E-mail duplicado resulta em auth.ErrEmailTaken.
func (r *UserRepository) Create(ctx context.Context, email, passwordHash string) (auth.User, error) {
	const q = `INSERT INTO users (email, password_hash) VALUES ($1, $2)
	           RETURNING id, email, password_hash, created_at`
	var u auth.User
	err := r.pool.QueryRow(ctx, q, email, passwordHash).Scan(&u.ID, &u.Email, &u.PasswordHash, &u.CreatedAt)
	if err != nil {
		if isUniqueViolation(err) {
			return auth.User{}, auth.ErrEmailTaken
		}
		return auth.User{}, fmt.Errorf("inserir usuário: %w", err)
	}
	return u, nil
}

// GetByEmail busca um usuário pelo e-mail. Inexistente: auth.ErrUserNotFound.
func (r *UserRepository) GetByEmail(ctx context.Context, email string) (auth.User, error) {
	const q = `SELECT id, email, password_hash, created_at FROM users WHERE email = $1`
	var u auth.User
	err := r.pool.QueryRow(ctx, q, email).Scan(&u.ID, &u.Email, &u.PasswordHash, &u.CreatedAt)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return auth.User{}, auth.ErrUserNotFound
		}
		return auth.User{}, fmt.Errorf("buscar usuário por e-mail: %w", err)
	}
	return u, nil
}
