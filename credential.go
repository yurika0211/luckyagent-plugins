package plugins

import (
	"encoding/json"
	"errors"
	"regexp"
)

// CredentialRequirement describes a fixed broker operation. No reference,
// user values, environment variables or arbitrary headers belong in a bundle.
type CredentialRequirement struct {
	Kind       string `json:"kind"`
	Purpose    string `json:"purpose"`
	Scope      string `json:"scope"`
	Permission string `json:"permission"`
	Field      string `json:"field"`
	Service    string `json:"service"`
}

var publicLabel = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`)

func (r *CredentialRequirement) UnmarshalJSON(b []byte) error {
	obj, err := parseObject(b)
	if err != nil || len(obj) != 6 {
		return errors.New("invalid credential requirement")
	}
	for k, v := range map[string]*string{"kind": &r.Kind, "purpose": &r.Purpose, "permission": &r.Permission, "field": &r.Field, "scope": &r.Scope, "service": &r.Service} {
		if json.Unmarshal(obj[k], v) != nil || !publicLabel.MatchString(*v) {
			return errors.New("invalid credential requirement field")
		}
	}
	// Reserved Google identities must never fall through to generic HTTP.
	if want, ok := googleReadRequirement(r.Service); ok {
		if *r != want {
			return errors.New("invalid Google read operation")
		}
		return nil
	}
	if _, ok := googleReadRequirement(r.Scope); ok {
		return errors.New("reserved Google broker scope")
	}
	if r.Kind == "managed_http" && r.Permission == "http.read_status" && (r.Field == "access_token" || r.Field == "api_key") {
		return nil
	}
	if r.Kind == "managed_http" && r.Permission == "tencent_map.read" && r.Field == "api_key" &&
		r.Service == "tencent-map" && r.Scope == "tencent-map" && r.Purpose == "maps-read" {
		return nil
	}
	if r.Kind == "managed_mail" && r.Permission == "netease_mail.read" && r.Field == "client_code" &&
		r.Service == "netease-mail" && r.Scope == "netease-mail" && r.Purpose == "inbox-read" {
		return nil
	}
	return errors.New("unsupported broker operation")
}
