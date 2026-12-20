# AppleDouble with APFS v3

Package builds and extraction use the [APFS v3 AppleDouble codec](https://github.com/deploymenttheory/go-apfs-v3/tree/v0.2.0/appledouble)
from the published v0.2.0 module. The codec reads sections of a caller-owned
source. The package adapter copies decoded values before returning so callers
can reuse the archive buffer. Encoding supplies readers over the existing
values and writes the sidecar with the same stable attribute order as pkgbuild.

## Upgrading callers

Continue to import `github.com/deploymenttheory/go-macos-pkg/pkg/appledouble`
for package archives. The fields of `File` and `Attr`, the `Encode`, `Empty`
and `Xattrs` methods, and the sidecar helpers remain available.

- `File` and `Attr` are now package types. Code that used the old APFS v2
  aliases interchangeably must convert its data explicitly. The inherited
  v2 filesystem methods `ACLUpdate` and `QuarantineUpdates` are no longer
  available. Keep filesystem policy in the host application.
- Check errors with `errors.Is` against this package's `ErrNotAppleDouble`
  and `ErrTooLarge`. These errors no longer share identity with v2.
- V3 rejects overlapping attribute values and unsupported layouts. The adapter
  also enforces package limits of 127 UTF-8 bytes per attribute name and
  exactly 32 bytes for FinderInfo. As before, the package representation
  omits the debug tag and attribute flags.

## Verification

Run `go test ./pkg/appledouble ./pkg/flatpkg` for codec interoperability,
native sidecar fixtures and package round trips. On macOS, run
`go test -count=1 ./acceptance/` for comparisons with Apple's package tools.
For byte comparisons between revisions, use the same source tree, source date
epoch and generator version. Build both CLIs with `-buildvcs=false` to keep
the working tree status out of PackageInfo.

## macOS 27 producer defaults

The merged migration exposed a pre-existing default-relocation mismatch. Apple
changed the producer default in macOS 27; it was independent of the APFS codec.
The follow-up correction adopts that default on every build host and retains
the previous behavior explicitly. See [bundle relocation](bundle-relocation.md)
for the API/CLI options, independent native evidence and test coverage.
