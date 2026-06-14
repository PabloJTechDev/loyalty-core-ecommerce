package catalog

import "context"

type ListProductsUseCase struct {
	repo IRepository
}

func NewListProductsUseCase(repo IRepository) *ListProductsUseCase {
	return &ListProductsUseCase{repo: repo}
}

func (uc *ListProductsUseCase) Execute(ctx context.Context) ([]Product, error) {
	return uc.repo.ListProducts(ctx)
}
