package doku

import "time"

var queryRules = []rule{
	{name: "originalReferenceNo", required: true, max: 64},
	{name: "originalPartnerReferenceNo", required: true, max: 64},
	{name: "serviceCode", required: true, max: 2, pattern: serviceCodePattern},
	{name: "merchantId", required: true, max: 64},
}

type queryResponse struct {
	result
	OriginalReferenceNo        string    `json:"originalReferenceNo"`
	OriginalPartnerReferenceNo string    `json:"originalPartnerReferenceNo"`
	ServiceCode                string    `json:"serviceCode"`
	LatestTransactionStatus    string    `json:"latestTransactionStatus"`
	TransactionStatusDesc      string    `json:"transactionStatusDesc"`
	PaidTime                   string    `json:"paidTime"`
	Amount                     amount    `json:"amount"`
	FeeAmount                  amount    `json:"feeAmount"`
	AdditionalInfo             queryInfo `json:"additionalInfo"`
}

type queryInfo struct {
	ApprovalCode   string `json:"approvalCode"`
	ConvenienceFee string `json:"convenienceFee"`
	IssuerID       string `json:"issuerId"`
	IssuerName     string `json:"issuerName"`
	TerminalID     string `json:"terminalId"`
	CustomerName   string `json:"customerName"`
}

// find returns the transaction for a partner reference. DOKU's own reference is
// checked too when it was sent. A pending QR past its expiry becomes canceled.
func (s *Server) find(merchantID, partnerRef, ref string, now time.Time) *transaction {
	tx := s.txs[partnerRef]
	if tx == nil || merchantID != s.cfg.MerchantID || (ref != "" && ref != tx.ReferenceNo) {
		return nil
	}
	if tx.Status == statusPending && !now.Before(tx.ExpiresAt) {
		tx.Status = statusCanceled
	}
	return tx
}

func (s *Server) query(f fields, now time.Time) (any, *apiError) {
	tx := s.find(f["merchantId"], f["originalPartnerReferenceNo"], f["originalReferenceNo"], now)
	if tx == nil {
		return nil, errTxNotFound
	}
	info := queryInfo{ApprovalCode: tx.ApprovalCode, ConvenienceFee: "0.00", TerminalID: tx.TerminalID}
	if !tx.PaidAt.IsZero() {
		info.IssuerID, info.IssuerName, info.CustomerName = "93600000", "MOCK ISSUER", "MOCK CUSTOMER"
	}
	return queryResponse{
		result:                     success(svcQuery),
		OriginalReferenceNo:        tx.ReferenceNo,
		OriginalPartnerReferenceNo: tx.PartnerReferenceNo,
		ServiceCode:                f["serviceCode"],
		LatestTransactionStatus:    tx.Status,
		TransactionStatusDesc:      statusDesc[tx.Status],
		PaidTime:                   formatTime(tx.PaidAt),
		Amount:                     tx.Amount,
		FeeAmount:                  amount{"0.00", tx.Amount.Currency},
		AdditionalInfo:             info,
	}, nil
}
