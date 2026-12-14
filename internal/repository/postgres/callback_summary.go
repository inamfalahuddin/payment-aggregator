package postgres

import (
	"time"

	"payment-aggregator/internal/domain"
)

// lastCallbackSummary turns the lateral-join columns into the summary shown in list views.
// It returns nil when the transaction never had a notification.
func lastCallbackSummary(state *string, httpStatus *int, updatedAt *time.Time) *domain.CallbackSummary {
	if state == nil || updatedAt == nil {
		return nil
	}
	return &domain.CallbackSummary{
		State:      domain.CallbackState(*state),
		HTTPStatus: httpStatus,
		UpdatedAt:  *updatedAt,
	}
}
