package plugins

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// MarketplaceEntry points at a plugin bundle; fetching the catalog executes nothing.
type MarketplaceEntry struct {
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	Source      string `json:"source"`
	Ref         string `json:"ref,omitempty"`
	Subdir      string `json:"subdir,omitempty"`
}

type Marketplace struct {
	Name    string             `json:"name"`
	Plugins []MarketplaceEntry `json:"plugins"`
}

// SearchMarketplace reads a local or HTTPS catalog and resolves local bundle
// sources relative to that file. An HTTP catalog may refer only to HTTPS Git
// sources, so untrusted remote JSON cannot select a directory on the client.
func SearchMarketplace(ctx context.Context, source, query string) ([]MarketplaceEntry, error) {
	var data []byte
	remote := strings.HasPrefix(source, "https://")
	var err error
	if remote {
		u, parseErr := url.Parse(source)
		if parseErr != nil || u.Host == "" || u.User != nil {
			return nil, fmt.Errorf("invalid HTTPS marketplace URL")
		}
		request, requestErr := http.NewRequestWithContext(ctx, http.MethodGet, source, nil)
		if requestErr != nil {
			return nil, requestErr
		}
		client := &http.Client{Timeout: 20 * time.Second, CheckRedirect: func(r *http.Request, via []*http.Request) error {
			if len(via) >= 5 || r.URL.Scheme != "https" || r.URL.User != nil {
				return fmt.Errorf("unsafe marketplace redirect")
			}
			return nil
		}}
		response, fetchErr := client.Do(request)
		if fetchErr != nil {
			return nil, fmt.Errorf("fetch marketplace failed")
		}
		defer response.Body.Close()
		if response.StatusCode != http.StatusOK {
			return nil, fmt.Errorf("marketplace HTTP status %d", response.StatusCode)
		}
		data, err = io.ReadAll(io.LimitReader(response.Body, (1<<20)+1))
	} else {
		if strings.Contains(source, "://") {
			return nil, fmt.Errorf("marketplace requires a local file or HTTPS URL")
		}
		if err := rejectSymlinkComponents(source); err != nil {
			return nil, err
		}
		info, statErr := os.Lstat(source)
		if statErr != nil {
			return nil, statErr
		}
		if !info.Mode().IsRegular() || info.Size() > 1<<20 {
			return nil, fmt.Errorf("marketplace must be a regular file smaller than 1 MiB")
		}
		f, openErr := os.Open(source)
		if openErr != nil {
			return nil, openErr
		}
		defer f.Close()
		data, err = io.ReadAll(io.LimitReader(f, (1<<20)+1))
	}
	if err != nil {
		return nil, err
	}
	if len(data) > 1<<20 {
		return nil, fmt.Errorf("marketplace exceeds 1 MiB")
	}
	var catalog Marketplace
	if err := json.Unmarshal(data, &catalog); err != nil {
		return nil, fmt.Errorf("parse marketplace: %w", err)
	}
	if catalog.Name == "" || catalog.Plugins == nil {
		return nil, fmt.Errorf("marketplace requires name and plugins")
	}
	seen := map[string]bool{}
	result := make([]MarketplaceEntry, 0)
	for _, p := range catalog.Plugins {
		if err := validateName(p.Name); err != nil {
			return nil, fmt.Errorf("invalid marketplace plugin %q: %w", p.Name, err)
		}
		if seen[p.Name] || p.Source == "" {
			return nil, fmt.Errorf("invalid or duplicate marketplace plugin %q", p.Name)
		}
		seen[p.Name] = true
		if p.Subdir != "" && p.Subdir != "." {
			if err := validateCatalogRelativePath(p.Subdir); err != nil {
				return nil, fmt.Errorf("invalid plugin subdirectory: %w", err)
			}
		}
		if p.Ref != "" && (!gitRefPattern.MatchString(p.Ref) || strings.Contains(p.Ref, "..") || strings.HasSuffix(p.Ref, "/")) {
			return nil, fmt.Errorf("invalid plugin Git ref")
		}
		if strings.HasPrefix(p.Source, "https://") {
			if err := validateGitSourceURL(p.Source); err != nil {
				return nil, err
			}
		} else {
			if remote {
				return nil, fmt.Errorf("remote marketplace may only reference HTTPS Git sources")
			}
			if err := validateCatalogRelativePath(p.Source); err != nil {
				return nil, err
			}
			if p.Ref != "" {
				return nil, fmt.Errorf("local marketplace directory sources do not accept Git refs")
			}
			base, e := filepath.Abs(filepath.Dir(source))
			if e != nil {
				return nil, e
			}
			candidate := filepath.Join(base, p.Source)
			rel, e := filepath.Rel(base, candidate)
			if e != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
				return nil, fmt.Errorf("marketplace plugin source escapes catalog directory")
			}
			if err := rejectExistingSourceLinks(base, candidate); err != nil {
				return nil, err
			}
			p.Source = candidate
		}
		if query == "" || strings.Contains(strings.ToLower(p.Name+" "+p.Description), strings.ToLower(query)) {
			result = append(result, p)
		}
	}
	sort.Slice(result, func(i, j int) bool { return result[i].Name < result[j].Name })
	return result, nil
}

func validateCatalogRelativePath(path string) error {
	if path == "" || filepath.IsAbs(path) || strings.ContainsAny(path, "\\:\x00") || strings.HasPrefix(path, "/") {
		return fmt.Errorf("local marketplace source and subdirectory must be relative portable paths")
	}
	for _, part := range strings.Split(path, "/") {
		if part == ".." || part == "" {
			return fmt.Errorf("marketplace paths must not contain .. or empty components")
		}
	}
	return nil
}

// Catalogs may reference an example directory that is not checked out yet, but
// existing components must not redirect that relative source outside the tree.
func rejectExistingSourceLinks(base, candidate string) error {
	if err := rejectSymlinkComponents(base); err != nil {
		return err
	}
	rel, err := filepath.Rel(base, candidate)
	if err != nil {
		return err
	}
	current := base
	for _, part := range strings.Split(rel, string(filepath.Separator)) {
		if part == "." {
			continue
		}
		current = filepath.Join(current, part)
		info, err := os.Lstat(current)
		if os.IsNotExist(err) {
			return nil
		}
		if err != nil {
			return err
		}
		if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("local marketplace source components must be directories without symlinks")
		}
	}
	return nil
}

// PromptBody strips YAML frontmatter from the instructions sent to the model.
// Metadata is not executable shell syntax and is never evaluated.
func PromptBody(content string) string {
	content = strings.ReplaceAll(content, "\r\n", "\n")
	if strings.HasPrefix(content, "---\n") {
		if end := strings.Index(content[4:], "\n---\n"); end >= 0 {
			content = content[4+end+5:]
		}
	}
	return strings.TrimSpace(content)
}

// ExpandCommand implements a prompt macro, never shell command substitution.
func ExpandCommand(prompt Prompt, arguments string) string {
	body := PromptBody(prompt.Content)
	if strings.Contains(body, "$ARGUMENTS") {
		return strings.ReplaceAll(body, "$ARGUMENTS", arguments)
	}
	if strings.TrimSpace(arguments) != "" {
		body += "\n\nUser arguments:\n" + arguments
	}
	return body
}
