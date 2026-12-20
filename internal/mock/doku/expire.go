package doku

import "time"

var expireRules = []rule{
	{name: "partnerReferenceNo", required: true, max: 64},
	{name: "referenceNo", required: true, max: 64},
	{name: "merchantId", required: true, max: 64},
	{name: "reason", max: 128},
}

type expireResponse struct {
	result
	PartnerReferenceNo string `json:"partnerReferenceNo"`
	ReferenceNo        string `json:"referenceNo"`
	ExpiredDate        string `json:"expiredDate"`
}

func (s *Server) expire(f fields, now time.Time) (any, *apiError) {
	tx := s.find(f["merchantId"], f["partnerReferenceNo"], f["referenceNo"], now)
	if tx == nil {
		return nil, errQRNotFound
	}
	switch tx.Status {
	case statusPending:
	case statusCanceled:
		return nil, errQRExpired
	default:
		return nil, errNotPermitted
	}
	tx.Status = statusCanceled
	tx.ExpiresAt = now
	return expireResponse{
		result:             success(svcExpire),
		PartnerReferenceNo: tx.PartnerReferenceNo,
		ReferenceNo:        tx.ReferenceNo,
		ExpiredDate:        formatTime(now),
	}, nil
}
