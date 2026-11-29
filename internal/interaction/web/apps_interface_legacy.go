package web

import (
	"errors"
	"github.com/z-chenhao/assistant/internal/connectedapps"
	"github.com/z-chenhao/assistant/internal/plugin/appsinterface/contract"
)

// Exact pre-interface/default23/direct and captured native requests only.
// Managed missing/invalid profiles never call these historical policies.
// Delete when those concrete consumers and references retire.
func appErrorLegacyV1(err error) string {
	if errors.Is(err, connectedapps.ErrAuthConfigRequired) {
		return "This app requires your own OAuth app. Ask the installation owner to configure it in Composio, then reconnect."
	}
	switch {
	case errors.Is(err, connectedapps.ErrConflict):
		return "App connections changed. Refresh and try again."
	case errors.Is(err, connectedapps.ErrInvalid):
		return "Check the app, account alias and credential reference."
	case errors.Is(err, connectedapps.ErrDenied):
		return "This account cannot be used. Reconnect it to continue."
	case errors.Is(err, connectedapps.ErrAliasRequired):
		return "Choose a label for the additional account."
	case errors.Is(err, connectedapps.ErrLinkExpired):
		return "This authorization link has expired. Reconnect the account to continue."
	default:
		return "App service unavailable. Ask the installation owner to check the connection service."
	}
}

func appNoticesLegacyV1() contract.Notices {
	return contract.Notices{AccountSaved: "App settings updated.", ServiceSaved: "App connection service saved.", Unsaved: "Unsaved changes."}
}

func appAdvancedLegacyV1(facts int) bool { return facts != 0 }
