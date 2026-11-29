package users

import (
	"context"

	"github.com/Youssef-codin/topr/internal/db"
	repo "github.com/Youssef-codin/topr/internal/db/postgresql/sqlc"
)

type userRepo interface {
	GetUserByName(ctx context.Context, fullName string) ([]repo.User, error)
}

type UserRepo struct {
	db *db.DB
}

func NewRepo(database *db.DB) userRepo {
	return &UserRepo{db: database}
}

func (r *UserRepo) GetUserByName(ctx context.Context, fullName string) ([]repo.User, error) {
	return r.db.GetDBTX(ctx).GetUserByName(ctx, fullName)
}
