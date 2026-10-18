package plugins

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// bundleRoot deliberately does not use EvalSymlinks: a link must be rejected,
// rather than silently granting its target membership in the bundle.
func bundleRoot(root string) (string, error) {
	if strings.TrimSpace(root) == "" {
		return "", fmt.Errorf("plugin root is required")
	}
	abs, err := filepath.Abs(root)
	if err != nil {
		return "", fmt.Errorf("plugin root: %w", err)
	}
	if err := rejectSymlinkComponents(abs); err != nil {
		return "", err
	}
	info, err := os.Lstat(abs)
	if err != nil {
		return "", fmt.Errorf("plugin root: %w", err)
	}
	if !info.IsDir() {
		return "", fmt.Errorf("plugin root must be a directory")
	}
	return abs, nil
}

func resolveBundlePath(root, rel string) (string, error) {
	if strings.TrimSpace(rel) == "" || strings.ContainsRune(rel, 0) {
		return "", fmt.Errorf("plugin resource path is empty or invalid")
	}
	// Reject Windows separators as well, so bundles retain the same boundary
	// when installed on a different platform.
	portable := strings.ReplaceAll(rel, "\\", "/")
	if filepath.IsAbs(rel) || strings.HasPrefix(portable, "/") || strings.Contains(portable, ":") {
		return "", fmt.Errorf("plugin resource path %q must be relative to the plugin root", rel)
	}
	for _, part := range strings.Split(portable, "/") {
		if part == ".." {
			return "", fmt.Errorf("plugin resource path %q contains forbidden ..", rel)
		}
	}
	abs := filepath.Join(root, filepath.FromSlash(portable))
	if !withinRoot(root, abs) {
		return "", fmt.Errorf("plugin resource path %q escapes the plugin root", rel)
	}
	if err := rejectSymlinkComponents(abs); err != nil {
		return "", err
	}
	return abs, nil
}

func withinRoot(root, path string) bool {
	rel, err := filepath.Rel(root, path)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !filepath.IsAbs(rel)
}

func rejectSymlinkComponents(path string) error {
	parent := filepath.Dir(path)
	if parent != path {
		if err := rejectSymlinkComponents(parent); err != nil {
			return err
		}
	}
	info, err := os.Lstat(path)
	if err != nil {
		return fmt.Errorf("plugin path %q: %w", path, err)
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("plugin path %q is a symlink; symlinks are not supported", path)
	}
	return nil
}

var rootVariables = []string{"${LUCKY_PLUGIN_ROOT}", "${CODEX_PLUGIN_ROOT}", "${CLAUDE_PLUGIN_ROOT}"}

func expandRoot(value, root string) string {
	for _, variable := range rootVariables {
		value = strings.ReplaceAll(value, variable, root)
	}
	return value
}

// expandShellRoot quotes just the replacement fragment. It works for the
// usual unquoted, single-quoted and double-quoted plugin-root expressions,
// including roots containing spaces, apostrophes or shell metacharacters.
func expandShellRoot(value, root string) string {
	var out strings.Builder
	var quote byte
	for i := 0; i < len(value); {
		matched := false
		for _, variable := range rootVariables {
			if !strings.HasPrefix(value[i:], variable) {
				continue
			}
			switch quote {
			case '\'':
				out.WriteString(strings.ReplaceAll(root, "'", "'\\''"))
			case '"':
				replacer := strings.NewReplacer("\\", "\\\\", "\"", "\\\"", "$", "\\$", "`", "\\`")
				out.WriteString(replacer.Replace(root))
			default:
				out.WriteString("'" + strings.ReplaceAll(root, "'", "'\\''") + "'")
			}
			i += len(variable)
			matched = true
			break
		}
		if matched {
			continue
		}
		c := value[i]
		out.WriteByte(c)
		i++
		if c == '\\' && quote != '\'' && i < len(value) {
			out.WriteByte(value[i])
			i++
			continue
		}
		if c == '\'' || c == '"' {
			if quote == 0 {
				quote = c
			} else if quote == c {
				quote = 0
			}
		}
	}
	return out.String()
}
