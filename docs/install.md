# Installation storage and trust

The embedding host passes its plugin state directory to `NewManager`. LuckyAgent
uses `<runtime-home>/plugins`; this library does not choose the runtime home.
Installing a bundle never starts its MCP servers, commands, agents or hooks.
Remote installation invokes the system `git` executable to obtain source files.

## Sources and limits

`Install(ctx, source, options)` accepts an existing local directory or an explicit
HTTPS Git URL. Local directory sources are recorded as absolute paths. Git URLs
must not contain embedded credentials, query parameters or fragments; HTTP, SSH,
Git's scp syntax and local Git protocol URLs are rejected. Credential helpers,
interactive authentication and inherited Git configuration are disabled. Private
repositories requiring those authentication mechanisms are not supported.

Git clones do not recurse into submodules. Clone and checkout run with hooks
disabled, only the HTTPS protocol allowed, and HTTP redirects disabled. The
optional `Ref` selects a tag, branch or commit; the resolved commit is recorded
as `Entry.Revision`, separately from the requested `Entry.Ref`. Ordinary branch
names resolve to the clone's `origin` remote-tracking branches, including branches
other than the repository's default. If an unqualified name exists as both a tag
and a branch, installation rejects the ambiguity; select `refs/tags/<name>` or
`refs/heads/<name>` explicitly. A full commit object ID pins that exact commit;
a same-named tag or branch cannot redirect it. Updates use the same resolution rules.
A directory source
does not accept `Ref`: its copied bytes are identified by the content digest.

`Subdir` selects a directory inside the source. Absolute paths, `..`, Windows
separators and drive syntax are rejected. Its components must be directories
without symlinks. Copying excludes `.git` entries and rejects all other symlinks
and special files, including files not referenced by the manifest. The copied
snapshot is limited to 64 MiB of regular file contents and 10,000 combined files
and directories. These are snapshot-copy limits; they do not cap Git repository
history download size. Callers should bound remote operations with a context.

Regular files are copied with owner read/write permissions, adding owner execute
when the source has an execute bit. Directories use owner-only permissions. The
source directory is never used as the active installed bundle.

## Storage layout

```text
<runtime-home>/plugins/
  index.json
  bundles/
    review/
      <sha256-digest>/
        plugin.json
        skills/...
  .mutation.guard          # stable file for OS locking where supported
  .mutation.lock/          # legacy interlock and possible interruption marker
  .install-.../            # temporary staging; removed after the operation
```

`index.json` has this shape:

```json
{
  "version": 1,
  "entries": [
    {
      "name": "review",
      "version": "1.0.0",
      "source": "/path/to/source",
      "digest": "<64 lowercase hexadecimal characters>",
      "enabled": true,
      "trusted": false,
      "installed_at": "2026-10-18T01:00:00Z"
    }
  ]
}
```

Git entries may also contain `revision`, `ref` and `subdir`. The digest includes
relative paths, entry types, permissions, file sizes and file contents, including
unreferenced regular files and empty directories. `.git` is not copied. A path
under an existing digest is never overwritten, even during an explicit update.
Old snapshots remain on disk after an update. `Remove(name)` unregisters only the
index entry and retains content snapshots, because a running host may still hold
absolute paths to scripts or resources there. Uninstall takes effect for future
runtime assembly without breaking an already assembled runtime. There is no
automatic garbage collection in this version. Any future cache deletion must be
an explicit operation performed while affected runtimes are stopped.

Installation validates a staged copy before publishing it. Index writes use a
temporary file in the same root, sync and close that file, then replace
`index.json` with `os.Rename`. A failed update before index replacement leaves
the previous entry and its snapshot intact. There is no pre-delete fallback.

Atomic replacement has been verified on Linux. Go's `os.Rename` uses replacement
semantics on Windows, but the standard library does not guarantee an atomic
rename on non-Unix platforms. This implementation therefore does not promise
Unix-style atomic index replacement on Windows or other non-Unix systems.
Windows runtime behavior has not been verified. A replacement error is returned
to the caller, and the implementation never deletes the old index first.

## Enabling and updating

A bundle containing only Skills, command prompts or agent prompts is enabled
after installation. A bundle containing any MCP server or hook is installed
disabled unless that installation explicitly sets `Trust: true`. Installing a
trusted bundle only records permission; the embedding host owns execution and
connection lifecycle.

`Enable(name, true)` verifies the installed digest and manifest. It rejects a
bundle containing MCP servers or hooks unless the entry is trusted. Disabling
and removing remain possible when a snapshot is corrupt.

`Install` rejects an existing plugin name unless `Replace: true` is supplied.
`Update(ctx, name, options)` is the ordinary replacement operation: it reuses the
stored source, ref and subdirectory, enforces the original plugin name, and
replaces the index entry only after the new snapshot is valid. A nonempty ref or
subdirectory option overrides the stored value; use `Subdir: "."` to select the
repository root again.

Updates do not inherit the previous installation's execution trust. Trust must
be supplied for the current operation, including when newly resolved bytes have
a different digest. Without it, a replacement containing MCP servers or hooks
is disabled. A previously disabled plugin remains disabled after `Update`, even
if that update supplies trust; enabling it remains a separate deliberate action.

To trust an already installed disabled executable bundle, update it with
`Trust: true`, inspect the returned entry and then enable it. No bundle process
is executed by these manager operations.

## Corruption and concurrent operations

`List` checks each snapshot's digest and manifest against the index. A missing,
changed or invalid bundle produces `Installed.Error` with no `Bundle`, while
valid siblings remain available. Hosts must not activate an entry with an error,
even if its saved `enabled` flag is true. An unreadable, oversized or malformed
index is an error for the whole operation rather than an empty installation list.

Install, update, enable, disable and remove still create `.mutation.lock` so
older hosts also see an active mutation. On Windows, Linux, macOS and the
supported BSD targets the manager first holds an exclusive OS lock on the
persistent `.mutation.guard` file. The handle is released on process exit.
The next holder may reuse a lock directory containing only the empty
`guard-v1` marker directory. A live owner returns `ErrBusy`; time and process
IDs are never used to decide ownership. Keep the guard file in place and use
a local filesystem supporting these locks. This protocol does not coordinate
hosts that do not share the same OS locking semantics.

Unmarked directories (including older hosts or a crash during creation or
cleanup), unexpected contents and other platforms require manual inspection.
Confirm no mutation is running and check the index and snapshots before
removing an abandoned empty lock directory. Never delete `index.json` or
`bundles` to clear a lock. Interrupted staging directories are not automatically
garbage-collected. Recovery permits a new operation and does not replay one.
