package plugins

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCredentialRequirement(t *testing.T) {
	dir := t.TempDir()
	raw := `{"name":"example","version":"1.0.0","credential_requirement":{"kind":"managed_http","purpose":"status","permission":"http.read_status","scope":"work","service":"demo","field":"access_token"}}`
	load := func(doc string) (*Bundle, error) {
		if err := os.WriteFile(filepath.Join(dir, "plugin.json"), []byte(doc), 0600); err != nil {
			t.Fatal(err)
		}
		return Read(dir)
	}
	b, err := load(raw)
	if err != nil || !executableBundle(b) || b.Manifest.Credential.Scope != "work" {
		t.Fatal(err)
	}
	for _, s := range []string{strings.Replace(raw, "access_token", "refresh_token", 1), strings.Replace(raw, "read_status", "write", 1), strings.Replace(raw, `"scope"`, `"token":"no","scope"`, 1), strings.Replace(raw, `"scope"`, `"scope":"other","scope"`, 1), strings.Replace(raw, `"version"`, `"mcpServers":{"local":{"command":"demo","credential_ref":"x"}},"version"`, 1)} {
		if _, err := load(s); err == nil {
			t.Fatal("unsafe requirement accepted")
		}
	}
}
