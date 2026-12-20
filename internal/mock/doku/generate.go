package doku

import "time"

var generateRules = []rule{
	{name: "partnerReferenceNo", required: true, max: 64},
	{name: "amount.value", required: true, pattern: amountPattern},
	{name: "amount.currency", required: true, pattern: currencyPattern},
	{name: "merchantId", required: true, max: 64},
	{name: "terminalId", required: true, min: 3, max: 16, pattern: alphanumericPattern},
	{name: "validityPeriod"},
	{name: "additionalInfo.postalCode", required: true, max: 5, pattern: numericPattern},
	{name: "additionalInfo.feeType", required: true, pattern: feeTypePattern},
}

type generateResponse struct {
	result
	ReferenceNo        string       `json:"referenceNo"`
	PartnerReferenceNo string       `json:"partnerReferenceNo"`
	QRContent          string       `json:"qrContent"`
	TerminalID         string       `json:"terminalId"`
	AdditionalInfo     generateInfo `json:"additionalInfo"`
}

type generateInfo struct {
	ValidityPeriod string `json:"validityPeriod"`
	PostalCode     string `json:"postalCode"`
	FeeType        string `json:"feeType"`
}

func (s *Server) generate(f fields, now time.Time) (any, *apiError) {
	if f["merchantId"] != s.cfg.MerchantID {
		return nil, errMerchant
	}
	validity := f["validityPeriod"]
	if validity == "" {
		validity = defaultValidity
	}
	expiresAt, err := parseValidity(validity, now)
	if err != nil {
		return nil, errFormat("validityPeriod")
	}
	partnerRef := f["partnerReferenceNo"]
	if _, exists := s.txs[partnerRef]; exists {
		return nil, errInconsistent
	}

	ref := s.nextRef(now)
	tx := &transaction{
		PartnerReferenceNo: partnerRef,
		ReferenceNo:        ref,
		Amount:             amount{f["amount.value"], f["amount.currency"]},
		TerminalID:         f["terminalId"],
		QRContent:          buildQRContent(ref, f["terminalId"], f["additionalInfo.postalCode"], f["amount.value"]),
		Status:             statusPending,
		ExpiresAt:          expiresAt,
	}
	s.txs[partnerRef] = tx
	return generateResponse{
		result:             success(svcGenerate),
		ReferenceNo:        ref,
		PartnerReferenceNo: partnerRef,
		QRContent:          tx.QRContent,
		TerminalID:         tx.TerminalID,
		AdditionalInfo: generateInfo{
			ValidityPeriod: validity,
			PostalCode:     f["additionalInfo.postalCode"],
			FeeType:        f["additionalInfo.feeType"],
		},
	}, nil
}
