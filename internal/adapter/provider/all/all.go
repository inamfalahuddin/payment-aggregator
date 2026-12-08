// Package all compiles in every vendor module. To add a vendor:
//  1. create internal/adapter/provider/<name>/module.go that calls RegisterBuilder in init()
//  2. add one blank import below
//  3. add a [vendors.<name>] section and list it in vendors.enabled in .config.toml
//
// Each module declares its own endpoints in http.go (mounted at /v1/<vendor>/...).
// Admin routing (/v1/:vendor/circuit) and preferred_vendor are generic.
package all

import (
	_ "payment-aggregator/internal/adapter/provider/doku/nonsnap"
	_ "payment-aggregator/internal/adapter/provider/doku/snap/qris"
	_ "payment-aggregator/internal/adapter/provider/manjo"
	_ "payment-aggregator/internal/adapter/provider/midtrans"
	_ "payment-aggregator/internal/adapter/provider/xendit"
)
