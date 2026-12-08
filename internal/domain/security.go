package domain

type Role string

const (
	RoleAdmin       Role = "ADMIN"
	RoleFinance     Role = "FINANCE"
	RoleMerchantDev Role = "MERCHANT_DEV"
)

type AuthContext struct {
	MerchantID string
	Role       Role
	ClientIP   string
}
