package plugins

import (
	"encoding/json"
	"errors"
)

// The host owns OAuth and API calls. Each bundle names one fixed operation.
func googleReadRequirement(name string) (CredentialRequirement, bool) {
	r := CredentialRequirement{Kind: "managed_http", Field: "access_token", Scope: name, Service: name}
	switch name {
	case "gmail-managed":
		r.Purpose, r.Permission = "gmail-read", "google_gmail.read"
	case "google-calendar-managed":
		r.Purpose, r.Permission = "calendar-read", "google_calendar.read"
	default:
		return CredentialRequirement{}, false
	}
	return r, true
}

func validateGoogleReadBundle(b *Bundle, fields map[string]json.RawMessage) error {
	want, reserved := googleReadRequirement(b.Manifest.Name)
	r := b.Manifest.Credential
	if !reserved {
		if r != nil {
			if _, ok := googleReadRequirement(r.Service); ok {
				return errors.New("Google broker requires its matching plugin name")
			}
		}
		return nil
	}
	if b.Format != "lucky" || r == nil || *r != want {
		return errors.New("Google broker requires a native manifest and its matching read operation")
	}
	// Reject explicit contributions even when empty, plus any contributions
	// discovered by convention outside the manifest.
	for k := range fields {
		switch k {
		case "name", "version", "description", "credential_requirement":
		default:
			return errors.New("Google broker permits only name, version, description and credential_requirement")
		}
	}
	if len(b.MCPServers) != 0 || len(b.Hooks.PreToolUse) != 0 || len(b.Hooks.PostToolUse) != 0 ||
		len(b.Skills) != 0 || len(b.Commands) != 0 || len(b.Agents) != 0 {
		return errors.New("Google broker cannot contain other contributions")
	}
	return nil
}
