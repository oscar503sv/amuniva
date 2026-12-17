package transactions

import (
	"context"
	"errors"

	"github.com/oscar503sv/amuniva/backend/internal/spaces"
	"github.com/oscar503sv/amuniva/backend/internal/transactions/internal/repository"
)

var ErrInvalidCategoryKind = errors.New("invalid category kind")

type CategoryKind string

const (
	CategoryExpense CategoryKind = "EXPENSE"
	CategoryIncome  CategoryKind = "INCOME"
)

func (kind CategoryKind) Valid() bool { return kind == CategoryExpense || kind == CategoryIncome }

type Category struct {
	ID     string       `json:"id"`
	Kind   CategoryKind `json:"kind"`
	Name   string       `json:"name"`
	Active bool         `json:"active"`
}

type Categories struct{ db repository.DB }

func NewCategories(db repository.DB) *Categories { return &Categories{db: db} }

func (s *Categories) List(ctx context.Context, space spaces.AuthorizedSpace, kind CategoryKind) ([]Category, error) {
	if !space.IsPersonalOwner() {
		return nil, spaces.ErrSpaceNotFound
	}
	if kind != "" && !kind.Valid() {
		return nil, ErrInvalidCategoryKind
	}
	rows, err := repository.ListCategories(ctx, s.db, space, string(kind))
	if err != nil {
		return nil, err
	}
	result := make([]Category, len(rows))
	for i, row := range rows {
		result[i] = Category{ID: row.PublicID.String(), Kind: CategoryKind(row.Kind), Name: row.Name, Active: row.Active}
	}
	return result, nil
}
