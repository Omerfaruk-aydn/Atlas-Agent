package oauth

import "strings"

// AccountRiskWarning is shown before every subscription sign-in and every
// coding-plan key entry. Providers can suspend an account that is used
// outside their own official apps: a Google Antigravity account was
// disabled with a "violation of Terms of Service" error (PERMISSION_DENIED,
// TOS_VIOLATION) after being signed in through a third-party client.
const AccountRiskWarning = "Using a subscription or coding plan outside the provider's own app may violate its terms of service. The provider can restrict or permanently close the account, and Atlas cannot reverse that. Prefer an account you can afford to lose."

// AccountRiskTitle is the short heading for AccountRiskWarning.
const AccountRiskTitle = "Account warning"

// planKeyMarkers name the API-key providers that sell a coding or token
// plan: their keys are tied to a subscription and carry the same risk.
var planKeyMarkers = []string{"coding", "token-plan", "m-plan", "opencode-go"}

// IsCodingPlanProvider reports whether the catalog provider id sells a
// subscription coding or token plan paid with an API key.
func IsCodingPlanProvider(id string) bool {
	id = strings.ToLower(id)
	for _, marker := range planKeyMarkers {
		if strings.Contains(id, marker) {
			return true
		}
	}
	return false
}
