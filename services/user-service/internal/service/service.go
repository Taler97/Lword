// Package service contains user-service use cases and pure settings patch
// validation. The repository passed in is a real pgx Store in production.
package service

import (
	"context"

	"github.com/Taler97/retain-the-word/services/user-service/internal/repo"
)

type Service struct{ store *repo.Store }

func New(store *repo.Store) *Service { return &Service{store: store} }

func (s *Service) Settings(ctx context.Context, userID int64) (repo.Settings, error) {
	return s.store.Get(ctx, userID)
}

func (s *Service) UpdateSettings(ctx context.Context, userID int64, p repo.Patch) (repo.Settings, error) {
	return s.store.Update(ctx, userID, p)
}

func (s *Service) FSRSStatus(ctx context.Context, userID int64) (repo.Settings, error) {
	return s.store.Get(ctx, userID)
}

func (s *Service) Ping(ctx context.Context) error { return s.store.Ping(ctx) }
