package dashboard

// Only recognized subscription tiers may update providerSpecificData.
var validCodexPlans = map[string]bool{
	"free":       true,
	"plus":       true,
	"pro":        true,
	"team":       true,
	"enterprise": true,
	"edu":        true,
}
