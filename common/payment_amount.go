package common

// PaymentCurrencyMinorUnit follows the reference currency contract, including
// Stripe's legacy two-unit representation for ISK and UGX.
func PaymentCurrencyMinorUnit(currency string) int32 {
	switch currency {
	case "BIF", "CLP", "DJF", "GNF", "JPY", "KMF", "KRW", "MGA", "PYG", "RWF", "VND", "VUV", "XAF", "XOF", "XPF":
		return 0
	case "BHD", "IQD", "JOD", "KWD", "LYD", "OMR", "TND":
		return 3
	default:
		return 2
	}
}
