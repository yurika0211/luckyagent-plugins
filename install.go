package plugins

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"hash"
	"io"
	"io/fs"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

const (
	maxBundleBytes = int64(64 << 20)
	maxBundleFiles = 10000
)

var gitRevisionPattern = regexp.MustCompile(`^(?:[a-fA-F0-9]{40}|[a-fA-F0-9]{64})$`)
var gitRefPattern = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._/-]*$`)

func (m *Manager) Install(ctx context.Context, source string, options InstallOptions) (Installed, error) {
	if options.TencentMapAPI {
		if m.apiMap == nil || !options.Trust || len(options.ExpectedDigest) != 64 ||
			strings.Trim(options.ExpectedDigest, "0123456789abcdef") != "" {
			return Installed{}, fmt.Errorf("Tencent Map API installation requires the selected catalog, explicit trust and reviewed digest")
		}
		unlock, err := m.apiMap.lock()
		if err != nil {
			return Installed{}, err
		}
		defer unlock()
		return m.apiMap.install(ctx, source, options, tencentMapName)
	}
	unlock, err := m.lock()
	if err != nil {
		return Installed{}, err
	}
	defer unlock()
	return m.install(ctx, source, options, "")
}

// Update resolves the stored source again. Trust is always supplied for this
// operation; an older digest's trust is never transferred to replacement bytes.
func (m *Manager) Update(ctx context.Context, name string, options InstallOptions) (Installed, error) {
	if options.TencentMapAPI || (m.apiMap != nil && name == tencentMapName) {
		return Installed{}, fmt.Errorf("replace the Tencent Map API bundle through a reviewed host installation")
	}
	if err := validateName(name); err != nil {
		return Installed{}, err
	}
	unlock, err := m.lock()
	if err != nil {
		return Installed{}, err
	}
	defer unlock()
	index, err := m.readIndex()
	if err != nil {
		return Installed{}, err
	}
	for _, entry := range index.Entries {
		if entry.Name != name {
			continue
		}
		if options.Ref == "" {
			options.Ref = entry.Ref
		}
		if options.Subdir == "" {
			options.Subdir = entry.Subdir
		}
		options.Replace = true
		return m.install(ctx, entry.Source, options, name)
	}
	return Installed{}, fmt.Errorf("plugin %q is not installed", name)
}

func (m *Manager) install(ctx context.Context, source string, options InstallOptions, expectedName string) (Installed, error) {
	if err := ctx.Err(); err != nil {
		return Installed{}, err
	}
	index, err := m.readIndex()
	if err != nil {
		return Installed{}, err
	}
	staging, err := os.MkdirTemp(m.root, ".install-")
	if err != nil {
		return Installed{}, fmt.Errorf("stage plugin installation: %w", err)
	}
	defer os.RemoveAll(staging)
	resolved, recordedSource, revision, err := resolveSource(ctx, source, options.Ref, staging)
	if err != nil {
		return Installed{}, err
	}
	selected, err := selectSubdir(resolved, options.Subdir)
	if err != nil {
		return Installed{}, err
	}
	if insideDirectory(selected, staging) {
		return Installed{}, fmt.Errorf("plugin source must not contain its installation staging directory")
	}
	snapshot := filepath.Join(staging, "bundle")
	if err := copyDirectory(ctx, selected, snapshot); err != nil {
		return Installed{}, fmt.Errorf("copy plugin bundle: %w", err)
	}
	bundle, err := Read(snapshot)
	if err != nil {
		return Installed{}, fmt.Errorf("validate plugin bundle: %w", err)
	}
	name := bundle.Manifest.Name
	if err := validateName(name); err != nil {
		return Installed{}, err
	}
	if expectedName != "" && name != expectedName {
		return Installed{}, fmt.Errorf("updated plugin name %q differs from installed name %q", name, expectedName)
	}
	if err := m.validateCatalogBundle(bundle); err != nil {
		return Installed{}, err
	}
	existingIndex := -1
	for i, entry := range index.Entries {
		if entry.Name == name {
			existingIndex = i
			if !options.Replace {
				return Installed{}, fmt.Errorf("plugin %q is already installed; use update to replace it", name)
			}
			break
		}
	}
	digest, err := hashDirectory(snapshot)
	if err != nil {
		return Installed{}, err
	}
	if options.ExpectedDigest != "" && digest != options.ExpectedDigest {
		return Installed{}, fmt.Errorf("plugin snapshot does not match the reviewed digest")
	}
	entry := Entry{
		Name: name, Version: bundle.Manifest.Version, Source: recordedSource,
		Revision: revision, Ref: options.Ref, Subdir: options.Subdir, Digest: digest,
		Trusted: options.Trust, Enabled: !executableBundle(bundle) || options.Trust,
		InstalledAt: time.Now().UTC().Format(time.RFC3339Nano),
	}
	if expectedName != "" && existingIndex >= 0 && !index.Entries[existingIndex].Enabled {
		entry.Enabled = false
	}
	if err := m.verifyPrivateCatalog(); err != nil {
		return Installed{}, err
	}
	parent := filepath.Join(m.root, "bundles", name)
	if err := ensureDirectory(filepath.Join(m.root, "bundles")); err != nil {
		return Installed{}, err
	}
	if err := ensureDirectory(parent); err != nil {
		return Installed{}, err
	}
	target := filepath.Join(parent, digest)
	created := false
	if _, err := os.Lstat(target); os.IsNotExist(err) {
		if err := os.Rename(snapshot, target); err != nil {
			return Installed{}, fmt.Errorf("publish plugin snapshot: %w", err)
		}
		created = true
	} else if err != nil {
		return Installed{}, err
	} else {
		// Never overwrite bytes under a digest, including a corrupt old copy.
		if _, err := m.inspect(entry); err != nil {
			return Installed{}, err
		}
	}
	installed, err := m.inspect(entry)
	if err != nil {
		if created {
			_ = os.RemoveAll(target)
		}
		return Installed{}, err
	}
	if existingIndex < 0 {
		index.Entries = append(index.Entries, entry)
	} else {
		index.Entries[existingIndex] = entry
	}
	if err := m.writeIndex(index); err != nil {
		if created {
			_ = os.RemoveAll(target)
		}
		return Installed{}, err
	}
	return installed, nil
}

func resolveSource(ctx context.Context, source, ref, staging string) (path, recorded, revision string, err error) {
	source = strings.TrimSpace(source)
	if source == "" {
		return "", "", "", fmt.Errorf("plugin source is empty")
	}
	if strings.Contains(source, "://") || strings.HasPrefix(source, "git@") || strings.HasPrefix(source, "ssh:") {
		if err := validateGitSourceURL(source); err != nil {
			return "", "", "", err
		}
		if ref != "" && (!gitRefPattern.MatchString(ref) || strings.Contains(ref, "..") || strings.HasSuffix(ref, "/")) {
			return "", "", "", fmt.Errorf("Git ref must be a tag, branch or commit name")
		}
		clone := filepath.Join(staging, "source")
		if _, err := runGit(ctx, "clone", "--no-checkout", "--no-recurse-submodules", "--", source, clone); err != nil {
			return "", "", "", err
		}
		revision, err = resolveGitRevision(ctx, clone, ref)
		if err != nil {
			return "", "", "", err
		}
		if _, err := runGit(ctx, "-C", clone, "checkout", "--detach", "--no-recurse-submodules", revision); err != nil {
			return "", "", "", err
		}
		return clone, source, revision, nil
	}
	// Ref has no meaning for a directory snapshot; rejecting it avoids implying
	// the copied bytes were selected from the requested Git revision.
	if ref != "" {
		return "", "", "", fmt.Errorf("a Git ref cannot be used with a local directory source")
	}
	abs, err := filepath.Abs(source)
	if err != nil {
		return "", "", "", err
	}
	if err := rejectSymlinkComponents(abs); err != nil {
		return "", "", "", fmt.Errorf("local plugin source: %w", err)
	}
	info, err := os.Lstat(abs)
	if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return "", "", "", fmt.Errorf("local plugin source must be a regular directory")
	}
	return abs, abs, "", nil
}

// A clone creates a local branch only for its default HEAD. Other branches are
// remote-tracking refs, so resolve them explicitly rather than relying on Git's
// abbreviated-name preference (which also silently prefers a colliding tag).
func resolveGitRevision(ctx context.Context, clone, ref string) (string, error) {
	if ref == "" || ref == "HEAD" {
		return readGitCommit(ctx, clone, "HEAD")
	}
	if !gitRefPattern.MatchString(ref) || strings.Contains(ref, "..") || strings.HasSuffix(ref, "/") {
		return "", fmt.Errorf("Git ref must be a tag, branch or commit name")
	}
	if gitRevisionPattern.MatchString(ref) {
		revision, err := readGitCommit(ctx, clone, ref)
		if err != nil {
			return "", err
		}
		if !strings.EqualFold(revision, ref) {
			return "", fmt.Errorf("requested Git commit ID did not resolve to that exact commit")
		}
		return revision, nil
	}
	if strings.HasPrefix(ref, "refs/heads/") {
		return readGitCommit(ctx, clone, "refs/remotes/origin/"+strings.TrimPrefix(ref, "refs/heads/"))
	}
	if strings.HasPrefix(ref, "refs/") {
		return readGitCommit(ctx, clone, ref)
	}
	tag, tagErr := readGitCommit(ctx, clone, "refs/tags/"+ref)
	if err := ctx.Err(); err != nil {
		return "", err
	}
	branch, branchErr := readGitCommit(ctx, clone, "refs/remotes/origin/"+ref)
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if tagErr == nil && branchErr == nil {
		return "", fmt.Errorf("Git ref %q names both a tag and a branch; use refs/tags/%s or refs/heads/%s", ref, ref, ref)
	}
	if tagErr == nil {
		return tag, nil
	}
	if branchErr == nil {
		return branch, nil
	}
	// Full/abbreviated commit IDs and explicit origin/<branch> refs retain
	// their normal Git meaning, after tag/branch ambiguity has been rejected.
	return readGitCommit(ctx, clone, ref)
}

func readGitCommit(ctx context.Context, clone, ref string) (string, error) {
	output, err := runGit(ctx, "-C", clone, "-c", "core.warnAmbiguousRefs=false", "rev-parse", "--verify", "--end-of-options", ref+"^{commit}")
	if err != nil {
		return "", err
	}
	revision := strings.TrimSpace(output)
	if !gitRevisionPattern.MatchString(revision) {
		return "", fmt.Errorf("Git returned an invalid resolved revision")
	}
	return revision, nil
}

func validateGitSourceURL(source string) error {
	remote, err := url.Parse(source)
	if err != nil || remote.Scheme != "https" || remote.Hostname() == "" || remote.Path == "" || remote.User != nil || remote.RawQuery != "" || remote.ForceQuery || strings.Contains(source, "#") || remote.Opaque != "" || strings.ContainsAny(source, "\r\n\x00") {
		return fmt.Errorf("Git plugin sources must be explicit HTTPS URLs without credentials, query or fragment")
	}
	return nil
}

func runGit(ctx context.Context, args ...string) (string, error) {
	fixed := []string{
		"-c", "core.hooksPath=" + os.DevNull,
		"-c", "credential.helper=", "-c", "core.askPass=",
		"-c", "protocol.allow=never", "-c", "protocol.https.allow=always",
		"-c", "protocol.file.allow=never", "-c", "protocol.ext.allow=never",
		"-c", "submodule.recurse=false", "-c", "fetch.recurseSubmodules=false",
		"-c", "http.followRedirects=false",
	}
	command := exec.CommandContext(ctx, "git", append(fixed, args...)...)
	for _, item := range os.Environ() {
		key, _, _ := strings.Cut(item, "=")
		if !strings.HasPrefix(strings.ToUpper(key), "GIT_") && key != "GCM_INTERACTIVE" {
			command.Env = append(command.Env, item)
		}
	}
	command.Env = append(command.Env, "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL="+os.DevNull,
		"GIT_CONFIG_SYSTEM="+os.DevNull, "GIT_TERMINAL_PROMPT=0", "GIT_LFS_SKIP_SMUDGE=1", "GCM_INTERACTIVE=never")
	var output boundedGitOutput
	command.Stdout = &output
	command.Stderr = &output
	err := command.Run()
	if err != nil {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		// Git output may include upstream URLs or authentication diagnostics. The
		// public error intentionally reports only the operation and exit status.
		return "", fmt.Errorf("Git source operation failed: %w", err)
	}
	return output.String(), nil
}

// Servers can emit arbitrarily long progress/error streams. Drain them without
// retaining unbounded process output; the resolved commit fits in this prefix.
type boundedGitOutput struct{ bytes.Buffer }

func (output *boundedGitOutput) Write(data []byte) (int, error) {
	length := len(data)
	remaining := (512 << 10) - output.Len()
	if remaining > 0 {
		if len(data) > remaining {
			data = data[:remaining]
		}
		_, _ = output.Buffer.Write(data)
	}
	return length, nil
}

func selectSubdir(root, subdir string) (string, error) {
	if subdir == "" || subdir == "." {
		return root, nil
	}
	if filepath.IsAbs(subdir) || strings.Contains(subdir, "\\") || strings.Contains(subdir, ":") {
		return "", fmt.Errorf("plugin subdirectory must be a relative path")
	}
	for _, part := range strings.Split(filepath.ToSlash(subdir), "/") {
		if part == ".." || part == "" {
			return "", fmt.Errorf("plugin subdirectory must not traverse outside the source")
		}
	}
	path := root
	for _, part := range strings.Split(filepath.ToSlash(subdir), "/") {
		if part == "." {
			continue
		}
		path = filepath.Join(path, part)
		info, err := os.Lstat(path)
		if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
			return "", fmt.Errorf("plugin subdirectory must contain only regular directories")
		}
	}
	return path, nil
}

func insideDirectory(parent, candidate string) bool {
	rel, err := filepath.Rel(parent, candidate)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !filepath.IsAbs(rel)
}

func copyDirectory(ctx context.Context, source, target string) error {
	if err := os.Mkdir(target, 0o700); err != nil {
		return err
	}
	var size int64
	count := 0
	return filepath.WalkDir(source, func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if path == source {
			return nil
		}
		if entry.Name() == ".git" {
			if entry.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		rel, err := filepath.Rel(source, path)
		if err != nil || !insideDirectory(source, path) {
			return fmt.Errorf("bundle path escapes its source")
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		count++
		if count > maxBundleFiles {
			return fmt.Errorf("plugin bundle exceeds %d files and directories", maxBundleFiles)
		}
		to := filepath.Join(target, rel)
		if entry.IsDir() {
			return os.Mkdir(to, 0o700)
		}
		if !info.Mode().IsRegular() {
			return fmt.Errorf("plugin bundle contains a symlink or special file: %s", rel)
		}
		size += info.Size()
		if size > maxBundleBytes {
			return fmt.Errorf("plugin bundle exceeds %d bytes", maxBundleBytes)
		}
		mode := os.FileMode(0o600)
		if info.Mode().Perm()&0o111 != 0 {
			mode = 0o700
		}
		return copyRegularFile(path, to, mode, info)
	})
}

func copyRegularFile(source, target string, mode os.FileMode, expectedInfo os.FileInfo) error {
	input, err := os.Open(source)
	if err != nil {
		return err
	}
	defer input.Close()
	info, err := input.Stat()
	if err != nil || !info.Mode().IsRegular() || !os.SameFile(info, expectedInfo) || info.Size() != expectedInfo.Size() {
		return fmt.Errorf("source file changed during plugin installation")
	}
	output, err := os.OpenFile(target, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
	if err != nil {
		return err
	}
	written, copyErr := io.Copy(output, io.LimitReader(input, expectedInfo.Size()+1))
	closeErr := output.Close()
	if copyErr != nil {
		return copyErr
	}
	if closeErr != nil {
		return closeErr
	}
	if written != expectedInfo.Size() {
		return fmt.Errorf("source file changed during plugin installation")
	}
	return nil
}

func hashDirectory(root string) (string, error) {
	digest := sha256.New()
	var size int64
	count := 0
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if path == root {
			if !entry.IsDir() || entry.Type()&os.ModeSymlink != 0 {
				return fmt.Errorf("plugin snapshot must be a directory")
			}
			return nil
		}
		count++
		if count > maxBundleFiles {
			return fmt.Errorf("plugin snapshot exceeds file limit")
		}
		rel, err := filepath.Rel(root, path)
		if err != nil || !insideDirectory(root, path) {
			return fmt.Errorf("snapshot path escapes its root")
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		if !info.IsDir() && !info.Mode().IsRegular() {
			return fmt.Errorf("snapshot contains a symlink or special file: %s", rel)
		}
		// Length-prefix each path and include entry type, mode, size and bytes.
		// This distinguishes empty directories, executable bits and path moves.
		entrySize := info.Size()
		if info.IsDir() {
			entrySize = 0
		}
		fmt.Fprintf(digest, "%d:%s:%o:%d:", len(filepath.ToSlash(rel)), filepath.ToSlash(rel), info.Mode(), entrySize)
		if info.IsDir() {
			return nil
		}
		size += info.Size()
		if size > maxBundleBytes {
			return fmt.Errorf("plugin snapshot exceeds size limit")
		}
		return hashRegularFile(digest, path, info.Size())
	})
	if err != nil {
		return "", err
	}
	return hex.EncodeToString(digest.Sum(nil)), nil
}

func hashRegularFile(digest hash.Hash, path string, expected int64) error {
	file, err := os.Open(path)
	if err != nil {
		return err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() != expected {
		return fmt.Errorf("plugin snapshot changed during verification")
	}
	written, err := io.Copy(digest, io.LimitReader(file, expected+1))
	if err != nil {
		return err
	}
	if written != expected {
		return fmt.Errorf("plugin snapshot changed during verification")
	}
	return nil
}
