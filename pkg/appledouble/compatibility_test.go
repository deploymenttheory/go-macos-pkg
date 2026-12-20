package appledouble

import (
	"bytes"
	"encoding/binary"
	"errors"
	"strings"
	"testing"

	shared "github.com/deploymenttheory/go-apfs-v3/appledouble"
	"github.com/deploymenttheory/go-apfs-v3/filesystem"
)

func TestSharedCodecCompatibility(t *testing.T) {
	if FinderInfoName != "com.apple.FinderInfo" || ResourceForkName != "com.apple.ResourceFork" || MaxHeader != 65536+18 {
		t.Fatal("package constants changed")
	}
	if name, ok := OwnerName("file"); ok || name != "" {
		t.Fatal(name, ok)
	}
	data := map[string][]byte{FinderInfoName: bytes.Repeat([]byte{42}, 32), ResourceForkName: []byte("fork"), "com.example.empty": {}, "z": []byte("last")}
	f := FromXattrs(data)
	f.Attrs = append(f.Attrs, Attr{"a", []byte("first")}, Attr{"a", []byte("second")})
	raw, err := f.Encode()
	if err != nil {
		t.Fatal(err)
	}
	if !Sniff(raw) || Sniff([]byte("ordinary")) {
		t.Fatal("sniff compatibility")
	}
	v, err := shared.Decode(t.Context(), bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	if len(v.Attributes) != 4 || string(v.Attributes[0].Name) != "a" || v.FinderInfo != f.FinderInfo || v.ResourceFork.Size() != 4 {
		t.Fatalf("unexpected v3 file: %+v", v)
	}
	var buf bytes.Buffer
	if err := shared.Write(t.Context(), &buf, v); err != nil {
		t.Fatal(err)
	}
	got, err := Decode(buf.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	clear(buf.Bytes())
	clear(data["z"])
	clear(data[ResourceForkName])
	if f.Empty() || string(f.ResourceFork) != "fork" || string(f.Xattrs()["z"]) != "last" {
		t.Fatal("borrowed input map")
	}
	m := got.Xattrs()
	if _, ok := m["com.example.empty"]; !ok || string(m["a"]) != "second" || string(m[ResourceForkName]) != "fork" || !bytes.Equal(m[FinderInfoName], data[FinderInfoName]) {
		t.Fatalf("round trip: %v", m)
	}
}

func TestCodecBoundaries(t *testing.T) {
	for _, name := range []string{"", "a\x00b", "\xff", strings.Repeat("a", 128)} {
		if _, err := FromXattrs(map[string][]byte{name: nil}).Encode(); err == nil {
			t.Fatalf("accepted name %q", name)
		}
	}
	if _, err := FromXattrs(map[string][]byte{FinderInfoName: {1}}).Encode(); err == nil {
		t.Fatal("short FinderInfo")
	}
	if _, err := Decode(nil); !errors.Is(err, ErrNotAppleDouble) {
		t.Fatal(err)
	}
	raw, err := FromXattrs(map[string][]byte{"a": {1}, "b": {2}}).Encode()
	if err != nil {
		t.Fatal(err)
	}
	// The second record must not alias the first value.
	copy(raw[136:140], raw[120:124])
	if _, err := Decode(raw); !errors.Is(err, filesystem.ErrCorrupt) {
		t.Fatalf("overlapping attributes: %v", err)
	}
	binary.BigEndian.PutUint32(raw[96:100], MaxHeader+1)
	if _, err := Decode(raw); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("limit: %v", err)
	}
}

func TestSpecialAttributeOrder(t *testing.T) {
	f := &File{Attrs: []Attr{
		{ResourceForkName, []byte("abcd")}, {ResourceForkName, []byte("xy")},
		{FinderInfoName, bytes.Repeat([]byte{1}, 32)}, {FinderInfoName, make([]byte, 32)},
	}, ResourceFork: []byte("z")}
	m := f.Xattrs()
	if _, ok := m[FinderInfoName]; ok || string(m[ResourceForkName]) != "zycd" {
		t.Fatal(m)
	}
}

func TestDecodePackageAttributeLimits(t *testing.T) {
	for _, name := range []string{"\xff", strings.Repeat("a", 128), FinderInfoName} {
		t.Run(name, func(t *testing.T) {
			// The v3 wire format accepts more than macOS package metadata does.
			wire := &shared.File{Attributes: []shared.Attribute{
				{Name: []byte(name), Value: bytes.NewReader([]byte{1})},
			}}
			var buf bytes.Buffer
			if err := shared.Write(t.Context(), &buf, wire); err != nil {
				t.Fatal(err)
			}
			if _, err := Decode(buf.Bytes()); err == nil {
				t.Fatalf("accepted invalid package attribute %q", name)
			}
		})
	}
}

func TestUnrecognisedLayout(t *testing.T) {
	raw, err := (&File{}).Encode()
	if err != nil {
		t.Fatal(err)
	}
	binary.BigEndian.PutUint16(raw[24:], 1)
	if _, err := Decode(raw); !errors.Is(err, ErrNotAppleDouble) {
		t.Fatal(err)
	}
}
