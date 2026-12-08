package service

import (
	"context"
	"fmt"

	"payment-aggregator/internal/domain"
	"payment-aggregator/internal/repository/postgres"
)

type ReportService struct {
	repo *postgres.ReportRepository
}

func NewReportService(repo *postgres.ReportRepository) *ReportService {
	return &ReportService{repo: repo}
}

func (s *ReportService) Monthly(ctx context.Context, merchantID string, year, month int) ([]postgres.MonthlyReportRow, error) {
	if year < 2020 || month < 1 || month > 12 {
		return nil, fmt.Errorf("%w: invalid year or month", domain.ErrValidation)
	}
	return s.repo.GetMonthlyReport(ctx, merchantID, year, month)
}

func (s *ReportService) Quarterly(ctx context.Context, merchantID string, year, quarter int) ([]postgres.QuarterlyReportRow, error) {
	if year < 2020 || quarter < 1 || quarter > 4 {
		return nil, fmt.Errorf("%w: invalid year or quarter", domain.ErrValidation)
	}
	return s.repo.GetQuarterlyReport(ctx, merchantID, year, quarter)
}
