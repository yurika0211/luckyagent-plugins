package plugins

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

var (
	pluginNamePattern = regexp.MustCompile(`^[a-z0-9]+(?:-[a-z0-9]+)*$`)
	semverPattern     = regexp.MustCompile(`^(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)(?:-([0-9A-Za-z-]+(?:\.[0-9A-Za-z-]+)*))?(?:\+[0-9A-Za-z-]+(?:\.[0-9A-Za-z-]+)*)?$`)
	mcpNamePattern    = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,63}$`)
)

func validateName(name string) error {
	if len(name) > 48 || !pluginNamePattern.MatchString(name) {
		return fmt.Errorf("plugin name must be a lowercase slug of 1 to 48 characters (letters, digits and single separating hyphens)")
	}
	return nil
}

func validateVersion(version string) error {
	match := semverPattern.FindStringSubmatch(version)
	if match == nil {
		return fmt.Errorf("plugin version %q must be a semantic version such as 1.0.0", version)
	}
	for _, part := range strings.Split(match[4], ".") {
		if len(part) > 1 && part[0] == '0' && strings.Trim(part, "0123456789") == "" {
			return fmt.Errorf("plugin version %q has a numeric prerelease identifier with a leading zero", version)
		}
	}
	return nil
}

// Read resolves a declarative bundle without running any plugin code or
// connecting to an external service. An invalid preferred manifest is an error;
// it is never silently replaced with another format's manifest.
func Read(root string) (*Bundle, error) {
	abs, err := bundleRoot(root)
	if err != nil {
		return nil, err
	}
	manifestPath, format, err := findManifest(abs)
	if err != nil {
		return nil, err
	}
	fields, err := readObject(manifestPath)
	if err != nil {
		return nil, fmt.Errorf("plugin manifest: %w", err)
	}
	if err := validateManifestFields(fields); err != nil {
		return nil, err
	}
	var manifest Manifest
	data, _ := json.Marshal(fields)
	if err := json.Unmarshal(data, &manifest); err != nil {
		return nil, fmt.Errorf("plugin manifest: %w", err)
	}
	if err := validateName(manifest.Name); err != nil {
		return nil, err
	}
	if err := validateVersion(manifest.Version); err != nil {
		return nil, err
	}
	bundle := &Bundle{Manifest: manifest, Format: format, Root: abs}
	for _, resource := range []struct {
		name   string
		target *[]Prompt
	}{
		{"skills", &bundle.Skills}, {"commands", &bundle.Commands}, {"agents", &bundle.Agents},
	} {
		paths, err := resourcePaths(fields[resource.name], resource.name)
		if err != nil {
			return nil, err
		}
		optional := len(fields[resource.name]) == 0
		*resource.target, err = collectPrompts(abs, resource.name, paths, optional)
		if err != nil {
			return nil, err
		}
	}
	if err := loadMCP(bundle, fields); err != nil {
		return nil, err
	}
	if err := loadHooks(bundle, fields["hooks"]); err != nil {
		return nil, err
	}
	if requirement := manifest.Credential; requirement != nil && (requirement.Permission == "tencent_map.read" || requirement.Permission == "netease_mail.read") {
		if manifest.Name != requirement.Service || len(bundle.MCPServers) != 0 || len(bundle.Hooks.PreToolUse) != 0 || len(bundle.Hooks.PostToolUse) != 0 ||
			len(bundle.Skills) != 0 || len(bundle.Commands) != 0 || len(bundle.Agents) != 0 {
			return nil, fmt.Errorf("Managed service needs a declarative host broker bundle without other contributions")
		}
	}
	if err := validateGoogleReadBundle(bundle, fields); err != nil {
		return nil, err
	}
	return bundle, nil
}

func findManifest(root string) (string, string, error) {
	for _, candidate := range []struct{ path, format string }{
		{".lucky-plugin/plugin.json", "lucky"}, {"plugin.json", "lucky"},
		{".codex-plugin/plugin.json", "codex"}, {".claude-plugin/plugin.json", "claude"},
	} {
		path, err := resolveBundlePath(root, candidate.path)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return "", "", err
		}
		info, err := os.Stat(path)
		if err != nil {
			return "", "", err
		}
		if !info.Mode().IsRegular() {
			return "", "", fmt.Errorf("plugin manifest %q must be a regular file", candidate.path)
		}
		return path, candidate.format, nil
	}
	return "", "", fmt.Errorf("plugin manifest not found (expected .lucky-plugin/plugin.json, plugin.json, .codex-plugin/plugin.json or .claude-plugin/plugin.json)")
}

func readObject(path string) (map[string]json.RawMessage, error) {
	data, err := readRegularFile(path)
	if err != nil {
		return nil, err
	}
	return parseObject(data)
}

func parseObject(data []byte) (map[string]json.RawMessage, error) {
	decoder := json.NewDecoder(bytes.NewReader(data))
	start, err := decoder.Token()
	if err != nil || start != json.Delim('{') {
		return nil, fmt.Errorf("expected a JSON object")
	}
	object := map[string]json.RawMessage{}
	for decoder.More() {
		key, err := decoder.Token()
		if err != nil {
			return nil, fmt.Errorf("invalid JSON object: %w", err)
		}
		name, ok := key.(string)
		if !ok {
			return nil, fmt.Errorf("expected a JSON object key")
		}
		if _, exists := object[name]; exists {
			return nil, fmt.Errorf("duplicate JSON field %q", name)
		}
		var value json.RawMessage
		if err := decoder.Decode(&value); err != nil {
			return nil, fmt.Errorf("JSON field %q: %w", name, err)
		}
		if err := validateNestedJSONFields(value); err != nil {
			return nil, fmt.Errorf("JSON field %q: %w", name, err)
		}
		object[name] = value
	}
	if _, err := decoder.Token(); err != nil {
		return nil, fmt.Errorf("invalid JSON object: %w", err)
	}
	if _, err := decoder.Token(); !errors.Is(err, io.EOF) {
		return nil, fmt.Errorf("unexpected data after JSON object")
	}
	return object, nil
}

// encoding/json otherwise silently accepts duplicate keys in nested objects,
// including executable MCP environment definitions and hooks inside arrays.
func validateNestedJSONFields(raw json.RawMessage) error {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 {
		return fmt.Errorf("empty JSON value")
	}
	switch raw[0] {
	case '{':
		_, err := parseObject(raw)
		return err
	case '[':
		var values []json.RawMessage
		if err := json.Unmarshal(raw, &values); err != nil {
			return err
		}
		for _, value := range values {
			if err := validateNestedJSONFields(value); err != nil {
				return err
			}
		}
	}
	return nil
}

func readRegularFile(path string) ([]byte, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("plugin file %q must be a regular file", path)
	}
	return os.ReadFile(path)
}

func validateManifestFields(fields map[string]json.RawMessage) error {
	// Metadata is harmless to retain as source material. Unknown nonempty fields
	// are rejected because they may describe execution capabilities we do not
	// implement; accepting them would falsely promise compatibility.
	known := map[string]bool{}
	for _, name := range []string{"name", "version", "description", "author", "authors", "homepage", "repository", "license", "keywords", "category", "displayName", "interface", "credential_requirement", "skills", "commands", "agents", "hooks", "mcpServers", "mcp_servers"} {
		known[name] = true
	}
	for _, name := range sortedKeys(fields) {
		if !known[name] && nonemptyJSON(fields[name]) {
			return fmt.Errorf("plugin manifest field %q is unsupported; this capability will not be loaded", name)
		}
	}
	return nil
}

func nonemptyJSON(raw json.RawMessage) bool {
	var value any
	if json.Unmarshal(raw, &value) != nil {
		return true
	}
	switch value := value.(type) {
	case nil:
		return false
	case string:
		return value != ""
	case bool:
		return value
	case float64:
		return value != 0
	case []any:
		return len(value) != 0
	case map[string]any:
		return len(value) != 0
	}
	return true
}

func resourcePaths(raw json.RawMessage, name string) ([]string, error) {
	if len(raw) == 0 {
		return []string{name}, nil
	}
	var single string
	if json.Unmarshal(raw, &single) == nil {
		if strings.TrimSpace(single) == "" {
			return nil, fmt.Errorf("plugin %s path cannot be empty", name)
		}
		return []string{single}, nil
	}
	var paths []string
	if err := json.Unmarshal(raw, &paths); err != nil || bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		return nil, fmt.Errorf("plugin %s must be a relative path or an array of relative paths", name)
	}
	return paths, nil
}

func collectPrompts(root, kind string, paths []string, optional bool) ([]Prompt, error) {
	var prompts []Prompt
	seenPaths := map[string]bool{}
	seenNames := map[string]bool{}
	for _, rel := range paths {
		path, err := resolveBundlePath(root, rel)
		if optional && errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("plugin %s: %w", kind, err)
		}
		info, err := os.Stat(path)
		if err != nil {
			return nil, err
		}
		base := path
		if !info.IsDir() {
			base = filepath.Dir(path)
		}
		add := func(file string) error {
			if seenPaths[file] {
				return nil
			}
			if kind == "skills" && filepath.Base(file) != "SKILL.md" {
				return nil
			}
			if kind != "skills" && !strings.EqualFold(filepath.Ext(file), ".md") {
				return nil
			}
			data, err := os.ReadFile(file)
			if err != nil {
				return err
			}
			var name string
			if kind == "skills" {
				name = filepath.Base(filepath.Dir(file))
			} else {
				name, _ = filepath.Rel(base, file)
				name = strings.TrimSuffix(filepath.ToSlash(name), filepath.Ext(file))
			}
			if seenNames[name] {
				return fmt.Errorf("duplicate plugin %s name %q", kind, name)
			}
			seenNames[name], seenPaths[file] = true, true
			prompts = append(prompts, Prompt{Name: name, Path: file, Content: string(data)})
			return nil
		}
		if info.IsDir() {
			err = filepath.WalkDir(path, func(file string, entry fs.DirEntry, walkErr error) error {
				if walkErr != nil {
					return walkErr
				}
				if entry.Type()&os.ModeSymlink != 0 {
					return fmt.Errorf("plugin resource %q is a symlink", file)
				}
				if entry.IsDir() {
					return nil
				}
				if !entry.Type().IsRegular() {
					return fmt.Errorf("plugin resource %q must be a regular file", file)
				}
				return add(file)
			})
		} else if !info.Mode().IsRegular() {
			err = fmt.Errorf("plugin resource %q must be a regular file", rel)
		} else {
			if kind == "skills" && filepath.Base(path) != "SKILL.md" || kind != "skills" && !strings.EqualFold(filepath.Ext(path), ".md") {
				return nil, fmt.Errorf("plugin %s resource %q has the wrong file type", kind, rel)
			}
			err = add(path)
		}
		if err != nil {
			return nil, fmt.Errorf("plugin %s: %w", kind, err)
		}
	}
	sort.Slice(prompts, func(i, j int) bool { return prompts[i].Name < prompts[j].Name })
	return prompts, nil
}

func loadMCP(bundle *Bundle, fields map[string]json.RawMessage) error {
	raw, exists := fields["mcpServers"]
	if alternative, ok := fields["mcp_servers"]; ok {
		if exists {
			return fmt.Errorf("plugin manifest cannot contain both mcpServers and mcp_servers")
		}
		raw, exists = alternative, true
	}
	if !exists {
		for _, name := range []string{".mcp.json", "mcp.json"} {
			path, err := resolveBundlePath(bundle.Root, name)
			if errors.Is(err, fs.ErrNotExist) {
				continue
			}
			if err != nil {
				return err
			}
			raw, err = readRegularFile(path)
			if err != nil {
				return err
			}
			exists = true
			break
		}
	}
	if !exists {
		return nil
	}
	var ref string
	if json.Unmarshal(raw, &ref) == nil {
		path, err := resolveBundlePath(bundle.Root, ref)
		if err != nil {
			return fmt.Errorf("plugin mcpServers: %w", err)
		}
		raw, err = readRegularFile(path)
		if err != nil {
			return err
		}
	}
	servers, err := parseObject(raw)
	if err != nil {
		return fmt.Errorf("plugin mcpServers: %w", err)
	}
	if wrapper, ok := servers["mcpServers"]; ok {
		if len(servers) != 1 {
			return fmt.Errorf("MCP configuration wrapper contains unsupported fields")
		}
		servers, err = parseObject(wrapper)
		if err != nil {
			return fmt.Errorf("plugin mcpServers: %w", err)
		}
	} else if wrapper, ok := servers["mcp_servers"]; ok {
		if len(servers) != 1 {
			return fmt.Errorf("MCP configuration wrapper contains unsupported fields")
		}
		servers, err = parseObject(wrapper)
		if err != nil {
			return err
		}
	}
	bundle.MCPServers = make(map[string]MCPServer, len(servers))
	for _, name := range sortedKeys(servers) {
		if !mcpNamePattern.MatchString(name) {
			return fmt.Errorf("invalid plugin MCP server name %q", name)
		}
		server, err := parseMCPServer(bundle.Root, servers[name])
		if err != nil {
			return fmt.Errorf("plugin MCP server %q: %w", name, err)
		}
		bundle.MCPServers[name] = server
	}
	return nil
}

func parseMCPServer(root string, raw json.RawMessage) (MCPServer, error) {
	fields, err := parseObject(raw)
	if err != nil {
		return MCPServer{}, err
	}
	aliases := map[string]string{"type": "transport", "credentialRef": "credential_ref", "timeoutSeconds": "timeout_seconds"}
	allowed := map[string]bool{}
	for _, field := range []string{"transport", "url", "command", "args", "env", "cwd", "credential_ref", "timeout_seconds", "disabled"} {
		allowed[field] = true
	}
	for _, key := range sortedKeys(fields) {
		canonical := key
		if alias, ok := aliases[key]; ok {
			canonical = alias
			if _, exists := fields[canonical]; exists {
				return MCPServer{}, fmt.Errorf("both %s and %s are configured", key, canonical)
			}
			fields[canonical] = fields[key]
			delete(fields, key)
		}
		if !allowed[canonical] {
			return MCPServer{}, fmt.Errorf("unsupported field %q (only stdio/http without headers or OAuth are supported)", key)
		}
	}
	data, _ := json.Marshal(fields)
	var server MCPServer
	if err := json.Unmarshal(data, &server); err != nil {
		return server, err
	}
	server.URL = expandRoot(server.URL, root)
	server.Command = expandRoot(server.Command, root)
	for i := range server.Args {
		server.Args[i] = expandRoot(server.Args[i], root)
	}
	for key, value := range server.Env {
		if key == "" || strings.ContainsAny(key, "=\x00") || strings.ContainsRune(value, 0) {
			return server, fmt.Errorf("invalid environment variable %q", key)
		}
		server.Env[key] = expandRoot(value, root)
	}
	if server.TimeoutSeconds < 0 || server.TimeoutSeconds > 3600 {
		return server, fmt.Errorf("timeout_seconds must be between 0 and 3600")
	}
	if server.Transport == "" {
		if server.URL != "" {
			server.Transport = "http"
		} else {
			server.Transport = "stdio"
		}
	}
	switch server.Transport {
	case "stdio":
		if strings.TrimSpace(server.Command) == "" || server.URL != "" {
			return server, fmt.Errorf("stdio requires command and cannot include url")
		}
		if server.CredentialRef != "" {
			return server, fmt.Errorf("stdio cannot use credential_ref; configure process env explicitly")
		}
		if !filepath.IsAbs(server.Command) && strings.ContainsAny(server.Command, "/\\") {
			server.Command, err = resolveBundlePath(root, server.Command)
			if err != nil {
				return server, err
			}
		} else if filepath.IsAbs(server.Command) && withinRoot(root, server.Command) {
			if err := rejectSymlinkComponents(server.Command); err != nil {
				return server, err
			}
		}
		if server.CWD == "" {
			server.CWD = root
		} else {
			server.CWD, err = resolveRuntimePath(root, server.CWD)
			if err != nil {
				return server, fmt.Errorf("cwd: %w", err)
			}
			info, statErr := os.Stat(server.CWD)
			if statErr != nil || !info.IsDir() {
				return server, fmt.Errorf("cwd must be an existing plugin directory")
			}
		}
	case "http":
		u, err := url.Parse(server.URL)
		if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") || u.User != nil || u.Fragment != "" {
			return server, fmt.Errorf("http requires an http(s) url without userinfo or fragment")
		}
		if server.Command != "" || len(server.Args) != 0 || len(server.Env) != 0 || server.CWD != "" {
			return server, fmt.Errorf("http cannot include command, args, env or cwd")
		}
	default:
		return server, fmt.Errorf("unsupported transport %q; expected stdio or http", server.Transport)
	}
	return server, nil
}

func resolveRuntimePath(root, path string) (string, error) {
	for _, part := range strings.Split(strings.ReplaceAll(path, "\\", "/"), "/") {
		if part == ".." {
			return "", fmt.Errorf("runtime path %q contains forbidden ..", path)
		}
	}
	expanded := expandRoot(path, root)
	if filepath.IsAbs(expanded) {
		if !withinRoot(root, expanded) {
			return "", fmt.Errorf("runtime path %q escapes the plugin root", path)
		}
		expanded, _ = filepath.Rel(root, expanded)
	}
	return resolveBundlePath(root, expanded)
}

func loadHooks(bundle *Bundle, raw json.RawMessage) error {
	if len(raw) == 0 {
		path, err := resolveBundlePath(bundle.Root, "hooks/hooks.json")
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		raw, err = readRegularFile(path)
		if err != nil {
			return err
		}
	}
	var ref string
	if json.Unmarshal(raw, &ref) == nil {
		path, err := resolveBundlePath(bundle.Root, ref)
		if err != nil {
			return fmt.Errorf("plugin hooks: %w", err)
		}
		raw, err = readRegularFile(path)
		if err != nil {
			return err
		}
	}
	fields, err := parseObject(raw)
	if err != nil {
		return fmt.Errorf("plugin hooks: %w", err)
	}
	if wrapper, ok := fields["hooks"]; ok {
		if len(fields) != 1 {
			return fmt.Errorf("plugin hooks wrapper contains unsupported fields")
		}
		fields, err = parseObject(wrapper)
		if err != nil {
			return fmt.Errorf("plugin hooks: %w", err)
		}
	}
	if bundle.Format != "lucky" && len(fields) > 0 {
		return fmt.Errorf("%s plugin hooks use an incompatible stdin/stdout protocol; convert this bundle to a Lucky manifest and pre_tool_use/post_tool_use hooks using Lucky Payload/Decision", bundle.Format)
	}
	for _, event := range sortedKeys(fields) {
		var target *[]Hook
		switch event {
		case "pre_tool_use":
			target = &bundle.Hooks.PreToolUse
		case "post_tool_use":
			target = &bundle.Hooks.PostToolUse
		case "PreToolUse", "PostToolUse":
			return fmt.Errorf("plugin hook event %q uses the Claude/Codex protocol; convert to pre_tool_use/post_tool_use using Lucky Payload/Decision", event)
		default:
			return fmt.Errorf("unsupported plugin hook event %q; only pre_tool_use/post_tool_use are supported", event)
		}
		*target, err = parseNativeHooks(bundle.Root, fields[event])
		if err != nil {
			return fmt.Errorf("plugin hook %s: %w", event, err)
		}
	}
	return nil
}

func parseNativeHooks(root string, raw json.RawMessage) ([]Hook, error) {
	var entries []json.RawMessage
	if err := json.Unmarshal(raw, &entries); err != nil || bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		return nil, fmt.Errorf("expected an array of hooks")
	}
	hooks := make([]Hook, 0, len(entries))
	for _, entry := range entries {
		fields, err := parseObject(entry)
		if err != nil {
			return nil, err
		}
		for key := range fields {
			switch key {
			case "match", "sources", "command", "script":
			default:
				return nil, fmt.Errorf("unsupported hook field %q", key)
			}
		}
		var h Hook
		decoder := json.NewDecoder(bytes.NewReader(entry))
		decoder.DisallowUnknownFields()
		if err := decoder.Decode(&h); err != nil {
			return nil, err
		}
		if err := resolveHook(root, &h); err != nil {
			return nil, err
		}
		hooks = append(hooks, h)
	}
	return hooks, nil
}

func resolveHook(root string, h *Hook) error {
	if (strings.TrimSpace(h.Command) == "") == (strings.TrimSpace(h.Script) == "") {
		return fmt.Errorf("hook requires exactly one of command or script")
	}
	if h.Script != "" {
		path, err := resolveRuntimePath(root, h.Script)
		if err != nil {
			return fmt.Errorf("hook script: %w", err)
		}
		info, err := os.Stat(path)
		if err != nil || !info.Mode().IsRegular() {
			return fmt.Errorf("hook script must be an existing regular file")
		}
		h.Script = path
	}
	h.Command = expandShellRoot(h.Command, root)
	return nil
}

func sortedKeys[V any](values map[string]V) []string {
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}
