// Package appledouble adapts the APFS v3 AppleDouble codec to the byte slices
// used by package builders and extractors. Decoded values own their bytes.
package appledouble

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"path"
	"slices"
	"strings"
	"unicode/utf8"

	shared "github.com/deploymenttheory/go-apfs-v3/appledouble"
	"github.com/deploymenttheory/go-apfs-v3/block"
	"github.com/deploymenttheory/go-apfs-v3/filesystem"
)

const (
	FinderInfoName   = "com.apple.FinderInfo"
	ResourceForkName = "com.apple.ResourceFork"
	// MaxHeader is the copyfile entry table limit. Values live outside the table.
	MaxHeader = 65536 + 18
)

var (
	ErrNotAppleDouble = errors.New("appledouble: not an AppleDouble file")
	ErrTooLarge       = errors.New("appledouble: header, data offsets or lengths exceed format or address-space limits")
)

// Attr is one extended attribute.
type Attr struct {
	Name  string
	Value []byte
}

// File contains the package's Finder info, resource fork and ordered attributes.
type File struct {
	FinderInfo   [32]byte
	ResourceFork []byte
	Attrs        []Attr
}

// IsSidecarName reports whether the final path component has the carrier prefix.
func IsSidecarName(name string) bool { return strings.HasPrefix(path.Base(name), "._") }

// SidecarName preserves the directory spelling used by the cpio archive.
func SidecarName(name string) string {
	dir, base := path.Split(name)
	return dir + "._" + base
}

// OwnerName returns the name carried by a sidecar.
func OwnerName(name string) (string, bool) {
	dir, base := path.Split(name)
	owner, ok := strings.CutPrefix(base, "._")
	if !ok {
		return "", false
	}
	return dir + owner, true
}

// FromXattrs copies the map, promoting the two dedicated slots. Keep a malformed
// FinderInfo value intact so Encode can reject it without changing its length.
func FromXattrs(attrs map[string][]byte) *File {
	var f File
	for name, value := range attrs {
		switch {
		case name == FinderInfoName && len(value) == len(f.FinderInfo):
			copy(f.FinderInfo[:], value)
		case name == ResourceForkName:
			f.ResourceFork = bytes.Clone(value)
		default:
			f.Attrs = append(f.Attrs, Attr{name, bytes.Clone(value)})
		}
	}
	f.sortAttrs()
	return &f
}

func (f *File) sortAttrs() {
	slices.SortStableFunc(f.Attrs, func(a, b Attr) int { return strings.Compare(a.Name, b.Name) })
}

// Xattrs projects ordered writes onto the file. A resource fork write replaces
// just its prefix, and a zero FinderInfo record clears an earlier value.
func (f *File) Xattrs() map[string][]byte {
	attrs := make(map[string][]byte, len(f.Attrs)+2)
	writeFork := func(value []byte) {
		if len(value) == 0 {
			return
		}
		old := attrs[ResourceForkName]
		if len(value) > len(old) {
			attrs[ResourceForkName] = bytes.Clone(value)
		} else {
			copy(old, value)
		}
	}
	for _, a := range f.Attrs {
		switch {
		case a.Name == ResourceForkName:
			writeFork(a.Value)
		case a.Name == FinderInfoName && len(a.Value) == 32 && [32]byte(a.Value) == [32]byte{}:
			delete(attrs, a.Name)
		default:
			attrs[a.Name] = a.Value
		}
	}
	if f.FinderInfo != [32]byte{} {
		attrs[FinderInfoName] = bytes.Clone(f.FinderInfo[:])
	}
	writeFork(f.ResourceFork)
	return attrs
}

// Empty reports whether a sidecar would carry any metadata.
func (f *File) Empty() bool {
	return len(f.Attrs) == 0 && len(f.ResourceFork) == 0 && f.FinderInfo == [32]byte{}
}

func validateAttribute(name string, size int64) error {
	if len(name) > 127 || !utf8.ValidString(name) || (name == FinderInfoName && size != 32) {
		return fmt.Errorf("appledouble: invalid package attribute %q", name)
	}
	return nil
}

// Encode retains pkgbuild's stable name order, including duplicate writes.
func (f *File) Encode() ([]byte, error) {
	f.sortAttrs()
	wire := shared.File{FinderInfo: f.FinderInfo, ResourceFork: bytes.NewReader(f.ResourceFork)}
	for _, a := range f.Attrs {
		if err := validateAttribute(a.Name, int64(len(a.Value))); err != nil {
			return nil, err
		}
		wire.Attributes = append(wire.Attributes, shared.Attribute{Name: []byte(a.Name), Value: bytes.NewReader(a.Value)})
	}
	var buf bytes.Buffer
	err := shared.Write(context.Background(), &buf, &wire)
	if errors.Is(err, filesystem.ErrLimit) {
		return nil, ErrTooLarge
	}
	if err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// Sniff reports whether the magic and version identify AppleDouble 2.
func Sniff(data []byte) bool {
	return bytes.HasPrefix(data, []byte("\x00\x05\x16\x07\x00\x02\x00\x00"))
}

// Decode materializes v3's checked, non-overlapping sections while the source
// is still valid. The caller can reuse the archive buffer immediately.
func Decode(data []byte) (*File, error) {
	if !Sniff(data) || len(data) < 82 ||
		binary.BigEndian.Uint16(data[24:]) != 2 || binary.BigEndian.Uint32(data[26:]) != 9 {
		return nil, ErrNotAppleDouble
	}
	wire, err := shared.Decode(context.Background(), bytes.NewReader(data))
	if errors.Is(err, filesystem.ErrLimit) {
		return nil, ErrTooLarge
	}
	if err != nil {
		return nil, err
	}
	f := &File{FinderInfo: wire.FinderInfo}
	f.ResourceFork, err = materialize(wire.ResourceFork)
	if err != nil {
		return nil, err
	}
	for _, a := range wire.Attributes {
		name := string(a.Name)
		if err := validateAttribute(name, a.Value.Size()); err != nil {
			return nil, err
		}
		value, err := materialize(a.Value)
		if err != nil {
			return nil, err
		}
		f.Attrs = append(f.Attrs, Attr{name, value})
	}
	return f, nil
}

func materialize(src block.Source) ([]byte, error) {
	if src.Size() == 0 {
		return nil, nil
	}
	b := make([]byte, src.Size())
	return b, block.ReadFull(src, b, 0)
}
