// winres writes Upfront's Windows resources as a COFF object the Go linker
// links into the main package: rsrc_windows_<arch>.syso (gitignored;
// scripts/build.sh regenerates it before every build).
//
//	RT_GROUP_ICON  id 1    the icon group: what Explorer shows for the exe, its
//	                       shortcut and its taskbar button (tools/install.ps1
//	                       points the Start menu shortcut at "<exe>,0")
//	RT_ICON        id 1..  the group's images, PNGs drawn by internal/icon at
//	                       16, 24, 32, 48, 64 and 256 px — the same code as the
//	                       tray icon, so the two can never drift apart
//	RT_VERSION     id 1    the version information: what Explorer's Details tab
//	                       shows and PowerShell's .VersionInfo reads
//	                       (tools/check_winres.py reads it back as a gate)
//
// A Go port of taskbud's scripts/winres.mjs, itself a port of mygo's resource
// builder (MIT, same author). Zero dependencies.
//
// Usage, from the repo root:
//
//	go run ./tools/winres syso [-arch amd64|arm64]   write rsrc_windows_<arch>.syso
//	go run ./tools/winres svg [-check] <file>        write the glyph as SVG, or fail if <file> is not it
package main

import (
	"bytes"
	"encoding/binary"
	"flag"
	"fmt"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"strings"

	"github.com/butageek/upfront/internal/icon"
)

const (
	rtIcon      = 3
	rtGroupIcon = 14
	rtVersion   = 16

	description = "Windows background helper that brings newly shown application windows to the front"
)

var iconSizes = []int{16, 24, 32, 48, 64, 256}

// language is the one the strings are written in: en-US, Unicode.
var language uint32 = 0x0409

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "winres:", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	if len(args) == 0 {
		return fmt.Errorf("usage: winres syso [-arch amd64|arm64] | svg [-check] <file>")
	}
	switch args[0] {
	case "syso":
		fs := flag.NewFlagSet("syso", flag.ExitOnError)
		arch := fs.String("arch", "amd64", "GOARCH the object is for")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		target, ok := architectures[*arch]
		if !ok {
			return fmt.Errorf("no Windows resources for %s", *arch)
		}
		version, err := readTrimmed("VERSION")
		if err != nil {
			return err
		}
		values, err := versionStrings(version)
		if err != nil {
			return err
		}
		images, err := iconImages()
		if err != nil {
			return err
		}
		blob := buildSyso(images, version, values, target.machine, target.reloc)
		name := "rsrc_windows_" + *arch + ".syso"
		if err := os.WriteFile(name, blob, 0o644); err != nil {
			return err
		}
		fmt.Printf("wrote %s (%d bytes): icon group with %d images, version %s\n", name, len(blob), len(images), version)
		return nil
	case "svg":
		fs := flag.NewFlagSet("svg", flag.ExitOnError)
		check := fs.Bool("check", false, "fail when the file is not what would be written")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		if fs.NArg() != 1 {
			return fmt.Errorf("usage: winres svg [-check] <file>")
		}
		want := icon.SVG()
		if !*check {
			if err := os.MkdirAll(filepath.Dir(fs.Arg(0)), 0o755); err != nil {
				return err
			}
			return os.WriteFile(fs.Arg(0), []byte(want), 0o644)
		}
		have, err := os.ReadFile(fs.Arg(0))
		if err != nil {
			return err
		}
		if string(have) != want {
			return fmt.Errorf("%s is not the glyph internal/icon draws: run `go run ./tools/winres svg %s` and commit it", fs.Arg(0), fs.Arg(0))
		}
		fmt.Printf("OK: %s is the glyph internal/icon draws\n", fs.Arg(0))
		return nil
	}
	return fmt.Errorf("unknown command %q", args[0])
}

// The COFF machine and the relocation type of relative addresses.
var architectures = map[string]struct{ machine, reloc uint16 }{
	"amd64": {0x8664, 0x0003}, // IMAGE_REL_AMD64_ADDR32NB
	"arm64": {0xaa64, 0x0002}, // IMAGE_REL_ARM64_ADDR32NB
}

func readTrimmed(path string) (string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(data)), nil
}

// versionStrings are what Explorer shows. The copyright line comes from
// LICENSE so the two cannot disagree.
func versionStrings(version string) (map[string]string, error) {
	license, err := readTrimmed("LICENSE")
	if err != nil {
		return nil, err
	}
	copyright := ""
	for _, line := range strings.Split(license, "\n") {
		if strings.HasPrefix(line, "Copyright") {
			copyright = line
			break
		}
	}
	if copyright == "" {
		return nil, fmt.Errorf("LICENSE has no Copyright line")
	}
	return map[string]string{
		"CompanyName":      "butageek",
		"FileDescription":  description,
		"FileVersion":      version,
		"InternalName":     "upfront",
		"LegalCopyright":   copyright,
		"OriginalFilename": "upfront.exe",
		"ProductName":      "Upfront",
		"ProductVersion":   version,
	}, nil
}

// iconImages is the glyph as PNGs, smallest first. Render gives BGRA; a PNG
// wants RGBA. Both are straight (non-premultiplied) alpha.
func iconImages() ([][]byte, error) {
	images := make([][]byte, 0, len(iconSizes))
	for _, size := range iconSizes {
		px := icon.Render(size, false)
		img := image.NewNRGBA(image.Rect(0, 0, size, size))
		for i := range size * size {
			img.Pix[i*4], img.Pix[i*4+1], img.Pix[i*4+2], img.Pix[i*4+3] = px[i*4+2], px[i*4+1], px[i*4], px[i*4+3]
		}
		var buf bytes.Buffer
		if err := png.Encode(&buf, img); err != nil {
			return nil, err
		}
		images = append(images, buf.Bytes())
	}
	return images, nil
}

// groupIcon is the GRPICONDIR that points at the RT_ICON resources.
func groupIcon(images [][]byte) []byte {
	group := make([]byte, 6+14*len(images))
	binary.LittleEndian.PutUint16(group[2:], 1) // type: icon
	binary.LittleEndian.PutUint16(group[4:], uint16(len(images)))
	for i, png := range images {
		e := 6 + 14*i
		dim := byte(iconSizes[i])
		group[e], group[e+1] = dim, dim                // 0 would mean 256
		binary.LittleEndian.PutUint16(group[e+4:], 1)  // color planes
		binary.LittleEndian.PutUint16(group[e+6:], 32) // bits per pixel
		binary.LittleEndian.PutUint32(group[e+8:], uint32(len(png)))
		binary.LittleEndian.PutUint16(group[e+12:], uint16(i+1))
	}
	return group
}

// node is one node of a version resource: length, value length, type, a
// UTF-16 key, the value and the children, each aligned on 32 bits from the
// node's start. wValueLength counts characters for text, bytes for binary.
func node(key string, value []byte, text bool, children ...[]byte) []byte {
	var b bytes.Buffer
	b.Write(make([]byte, 6))
	b.Write(utf16le(key + "\x00"))
	pad := func() {
		for b.Len()%4 != 0 {
			b.WriteByte(0)
		}
	}
	pad()
	if len(value) > 0 {
		b.Write(value)
	}
	for _, child := range children {
		pad()
		b.Write(child)
	}
	out := b.Bytes()
	binary.LittleEndian.PutUint16(out[0:], uint16(len(out)))
	valueLength := 0
	if len(value) > 0 {
		valueLength = len(value)
		if text {
			valueLength /= 2
		}
	}
	binary.LittleEndian.PutUint16(out[2:], uint16(valueLength))
	if text {
		binary.LittleEndian.PutUint16(out[4:], 1)
	}
	return out
}

// versionInfo is the VS_VERSIONINFO: the fixed file info, then the strings
// and the translation.
func versionInfo(version string, values map[string]string) []byte {
	var v [4]uint32
	for i, part := range strings.Split(version, ".") {
		var n uint32
		fmt.Sscanf(part, "%d", &n)
		if i < 4 {
			v[i] = n
		}
	}
	fixed := make([]byte, 52)
	binary.LittleEndian.PutUint32(fixed[0:], 0xfeef04bd) // dwSignature
	binary.LittleEndian.PutUint32(fixed[4:], 0x00010000) // dwStrucVersion
	binary.LittleEndian.PutUint32(fixed[8:], v[0]*0x10000+v[1])
	binary.LittleEndian.PutUint32(fixed[12:], v[2]*0x10000+v[3])
	copy(fixed[16:24], fixed[8:16])                       // dwProductVersion is the file version
	binary.LittleEndian.PutUint32(fixed[24:], 0x3f)       // dwFileFlagsMask
	binary.LittleEndian.PutUint32(fixed[32:], 0x00040004) // dwFileOS: VOS_NT_WINDOWS32
	binary.LittleEndian.PutUint32(fixed[36:], 1)          // dwFileType: VFT_APP

	// Explorer's order: the keys sorted, as the string table is ordered.
	keys := make([]string, 0, len(values))
	for k := range values {
		keys = append(keys, k)
	}
	sortStrings(keys)
	var table [][]byte
	for _, k := range keys {
		table = append(table, node(k, utf16le(values[k]+"\x00"), true))
	}
	// A table's key is its language and code page, 1200 for Unicode.
	stringTable := node(fmt.Sprintf("%04x04b0", language), nil, true, table...)
	translation := []byte{byte(language), byte(language >> 8), 0xb0, 0x04}
	return node("VS_VERSION_INFO", fixed, false,
		node("StringFileInfo", nil, true, stringTable),
		node("VarFileInfo", nil, true, node("Translation", translation, false)),
	)
}

func sortStrings(s []string) {
	for i := 1; i < len(s); i++ {
		for j := i; j > 0 && s[j] < s[j-1]; j-- {
			s[j], s[j-1] = s[j-1], s[j]
		}
	}
}

func utf16le(s string) []byte {
	units := utf16Encode(s)
	out := make([]byte, 0, 2*len(units))
	for _, u := range units {
		out = binary.LittleEndian.AppendUint16(out, u)
	}
	return out
}

func utf16Encode(s string) []uint16 {
	var units []uint16
	for _, r := range s {
		switch {
		case r < 0x10000:
			units = append(units, uint16(r))
		default:
			r -= 0x10000
			units = append(units, uint16(0xd800+(r>>10)), uint16(0xdc00+(r&0x3ff)))
		}
	}
	return units
}

// resourceSection is the .rsrc section: three levels of directories (type,
// id, language), the data entries, then the data. Directory entries point at
// subdirectories by offset from the section's start (high bit set); data
// entries hold virtual addresses, which the linker computes from the
// relocations returned next to the section.
func resourceSection(res map[int]map[int][]byte) ([]byte, []uint32) {
	types := make([]int, 0, len(res))
	for t := range res {
		types = append(types, t)
	}
	sortInts(types)
	dirSize := func(n int) int { return 16 + 8*n }
	size := dirSize(len(types))
	count := 0
	for _, t := range types {
		size += dirSize(len(res[t])) + len(res[t])*dirSize(1)
		count += len(res[t])
	}
	entriesAt := size
	dataAt := entriesAt + 16*count

	raw := make([]byte, dataAt)
	putDir := func(at, n int) { binary.LittleEndian.PutUint16(raw[at+14:], uint16(n)) }
	var relocs []uint32
	var data []byte
	putDir(0, len(types))
	next := dirSize(len(types))
	entry := entriesAt
	for i, t := range types {
		binary.LittleEndian.PutUint32(raw[16+8*i:], uint32(t))
		// The high bit marks an offset to a subdirectory.
		binary.LittleEndian.PutUint32(raw[16+8*i+4:], uint32(next)|0x80000000)
		ids := make([]int, 0, len(res[t]))
		for id := range res[t] {
			ids = append(ids, id)
		}
		sortInts(ids)
		idDir := next
		putDir(idDir, len(ids))
		next += dirSize(len(ids))
		for j, id := range ids {
			binary.LittleEndian.PutUint32(raw[idDir+16+8*j:], uint32(id))
			binary.LittleEndian.PutUint32(raw[idDir+16+8*j+4:], uint32(next)|0x80000000)
			putDir(next, 1)
			binary.LittleEndian.PutUint32(raw[next+16:], language)
			binary.LittleEndian.PutUint32(raw[next+20:], uint32(entry))
			next += dirSize(1)

			for len(data)%8 != 0 {
				data = append(data, 0)
			}
			blob := res[t][id]
			binary.LittleEndian.PutUint32(raw[entry:], uint32(dataAt+len(data))) // OffsetToData
			binary.LittleEndian.PutUint32(raw[entry+4:], uint32(len(blob)))
			relocs = append(relocs, uint32(entry))
			entry += 16
			data = append(data, blob...)
		}
	}
	section := append(raw, data...)
	for len(section)%4 != 0 {
		section = append(section, 0)
	}
	return section, relocs
}

func sortInts(s []int) {
	for i := 1; i < len(s); i++ {
		for j := i; j > 0 && s[j] < s[j-1]; j-- {
			s[j], s[j-1] = s[j-1], s[j]
		}
	}
}

// buildSyso is the COFF object holding the resources: a header, the .rsrc
// section, its relocations (one per data entry, each resolved against the
// section symbol), the section symbol and an empty string table.
func buildSyso(images [][]byte, version string, values map[string]string, machine, relocType uint16) []byte {
	icons := map[int][]byte{}
	for i, png := range images {
		icons[i+1] = png
	}
	res := map[int]map[int][]byte{
		rtIcon:      icons,
		rtGroupIcon: {1: groupIcon(images)},
		rtVersion:   {1: versionInfo(version, values)},
	}
	section, relocs := resourceSection(res)

	const headerSize, sectionHeaderSize = 20, 40
	rawAt := headerSize + sectionHeaderSize
	relocAt := rawAt + len(section)
	symbolsAt := relocAt + 10*len(relocs)

	out := make([]byte, symbolsAt+18+4)
	binary.LittleEndian.PutUint16(out[0:], machine)
	binary.LittleEndian.PutUint16(out[2:], 1) // NumberOfSections
	binary.LittleEndian.PutUint32(out[8:], uint32(symbolsAt))
	binary.LittleEndian.PutUint32(out[12:], 1) // NumberOfSymbols
	sh := out[headerSize:]
	copy(sh, ".rsrc")
	binary.LittleEndian.PutUint32(sh[16:], uint32(len(section))) // SizeOfRawData
	binary.LittleEndian.PutUint32(sh[20:], uint32(rawAt))
	binary.LittleEndian.PutUint32(sh[24:], uint32(relocAt))
	binary.LittleEndian.PutUint16(sh[32:], uint16(len(relocs)))
	// IMAGE_SCN_CNT_INITIALIZED_DATA | IMAGE_SCN_MEM_READ — and not
	// DISCARDABLE, which the linker would drop.
	binary.LittleEndian.PutUint32(sh[36:], 0x40000040)
	copy(out[rawAt:], section)
	for i, r := range relocs {
		rel := out[relocAt+10*i:]
		binary.LittleEndian.PutUint32(rel[0:], r)
		binary.LittleEndian.PutUint32(rel[4:], 0) // symbol 0: the section
		binary.LittleEndian.PutUint16(rel[8:], relocType)
	}
	symbol := out[symbolsAt:]
	copy(symbol, ".rsrc")
	binary.LittleEndian.PutUint16(symbol[12:], 1) // SectionNumber
	symbol[16] = 3                                // IMAGE_SYM_CLASS_STATIC
	binary.LittleEndian.PutUint32(out[len(out)-4:], 4)
	return out
}
