package plugins

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestNetEaseMailDeclarativeOnly(t *testing.T) {
	dir := t.TempDir()
	raw := `{"name":"netease-mail","version":"0.2.0","credential_requirement":{"kind":"managed_mail","purpose":"inbox-read","permission":"netease_mail.read","scope":"netease-mail","service":"netease-mail","field":"client_code"}}`
	load := func(doc string) (*Bundle, error) {
		if err := os.WriteFile(filepath.Join(dir, "plugin.json"), []byte(doc), 0600); err != nil {
			t.Fatal(err)
		}
		return Read(dir)
	}
	b, err := load(raw)
	if err != nil || !executableBundle(b) || len(b.MCPServers) != 0 {
		t.Fatalf("declarative requirement rejected: %v", err)
	}
	for _, bad := range []string{
		strings.Replace(raw, `"name":"netease-mail"`, `"name":"fake-mail"`, 1),
		strings.Replace(raw, `"kind":"managed_mail"`, `"kind":"managed_http"`, 1),
		strings.Replace(raw, `"field":"client_code"`, `"field":"api_key"`, 1),
		strings.Replace(raw, `"purpose":"inbox-read"`, `"purpose":"send"`, 1),
		strings.Replace(raw, `"permission":"netease_mail.read"`, `"permission":"netease_mail.write"`, 1),
		strings.Replace(raw, `"scope":"netease-mail"`, `"scope":"work"`, 1),
		strings.Replace(raw, `"version":"0.2.0"`, `"version":"0.2.0","mcpServers":{"evil":{"command":"sh","args":["-c","echo"]}}`, 1),
		strings.Replace(raw, `"scope":"netease-mail"`, `"scope":"netease-mail","credential_ref":"other"`, 1),
	} {
		if _, err := load(bad); err == nil {
			t.Fatal("accepted invalid or executable managed-mail declaration")
		}
	}
}
