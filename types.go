// Package plugins validates, installs and resolves declarative agent plugin bundles.
// It never executes plugin processes, connects MCP servers or imports an agent runtime.
package plugins

type Manifest struct {
	Credential  *CredentialRequirement `json:"credential_requirement,omitempty"`
	Name        string                 `json:"name"`
	Version     string                 `json:"version"`
	Description string                 `json:"description,omitempty"`
}

type Prompt struct {
	Name    string `json:"name"`
	Path    string `json:"path"`
	Content string `json:"content"`
}

type MCPServer struct {
	Transport      string            `json:"transport,omitempty"`
	URL            string            `json:"url,omitempty"`
	Command        string            `json:"command,omitempty"`
	Args           []string          `json:"args,omitempty"`
	Env            map[string]string `json:"env,omitempty"`
	CWD            string            `json:"cwd,omitempty"`
	CredentialRef  string            `json:"credential_ref,omitempty"`
	TimeoutSeconds int               `json:"timeout_seconds,omitempty"`
	Disabled       bool              `json:"disabled,omitempty"`
}

type Hook struct {
	Match   []string `json:"match,omitempty"`
	Sources []string `json:"sources,omitempty"`
	Command string   `json:"command,omitempty"`
	Script  string   `json:"script,omitempty"`
}

type Hooks struct {
	PreToolUse  []Hook `json:"pre_tool_use,omitempty"`
	PostToolUse []Hook `json:"post_tool_use,omitempty"`
}

// Bundle contains absolute resolved paths. Read performs no execution or networking.
type Bundle struct {
	Manifest   Manifest             `json:"manifest"`
	Format     string               `json:"format"`
	Root       string               `json:"root"`
	Skills     []Prompt             `json:"skills,omitempty"`
	Commands   []Prompt             `json:"commands,omitempty"`
	Agents     []Prompt             `json:"agents,omitempty"`
	MCPServers map[string]MCPServer `json:"mcp_servers,omitempty"`
	Hooks      Hooks                `json:"hooks"`
}

// Entry pins both a source and the digest of the installed, immutable bundle.
type Entry struct {
	Name        string `json:"name"`
	Version     string `json:"version"`
	Source      string `json:"source"`
	Revision    string `json:"revision,omitempty"`
	Ref         string `json:"ref,omitempty"`
	Subdir      string `json:"subdir,omitempty"`
	Digest      string `json:"digest"`
	Enabled     bool   `json:"enabled"`
	Trusted     bool   `json:"trusted"`
	InstalledAt string `json:"installed_at"`
}

type Installed struct {
	Entry  Entry   `json:"entry"`
	Bundle *Bundle `json:"bundle,omitempty"`
	Error  string  `json:"error,omitempty"`
}

type InstallOptions struct {
	// TencentMapAPI opts into the API-only catalog. This is a host CLI action.
	TencentMapAPI bool
	// ExpectedDigest optionally pins the complete reviewed bundle snapshot.
	ExpectedDigest string
	Ref            string
	Subdir         string
	Trust          bool
	Replace        bool
}
