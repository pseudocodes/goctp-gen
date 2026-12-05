package sdk

import (
	"bytes"
	"debug/elf"
	"debug/macho"
	"debug/pe"
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"strings"
)

var errUnsupported32Bit = errors.New("32-bit shared library ignored")

type image struct {
	os      string
	arches  []string
	roles   []string
	exports map[string][]string
}

func roles(names []string) []string {
	var md, td bool
	for _, name := range names {
		md = md || strings.Contains(name, "CreateFtdcMdApi")
		td = td || strings.Contains(name, "CreateFtdcTraderApi")
	}
	var result []string
	if md {
		result = append(result, "md")
	}
	if td {
		result = append(result, "trader")
	}
	return result
}
func machExports(f *macho.File) ([]string, error) {
	if f.Symtab == nil {
		return nil, fmt.Errorf("Mach-O has no symbol table")
	}
	var names []string
	for _, s := range f.Symtab.Syms {
		if s.Type&1 != 0 && s.Sect != 0 {
			names = append(names, strings.TrimPrefix(s.Name, "_"))
		}
	}
	return names, nil
}

func inspectImage(raw []byte) (image, error) {
	r := bytes.NewReader(raw)
	if f, e := elf.NewFile(r); e == nil {
		if f.Class == elf.ELFCLASS32 && f.Type == elf.ET_DYN {
			return image{}, errUnsupported32Bit
		}
		arch := map[elf.Machine]string{elf.EM_X86_64: "amd64", elf.EM_AARCH64: "arm64"}[f.Machine]
		if arch != "" && f.Class == elf.ELFCLASS64 && f.Type == elf.ET_DYN && (f.OSABI == elf.ELFOSABI_NONE || f.OSABI == elf.ELFOSABI_LINUX) {
			if f.OSABI == elf.ELFOSABI_NONE {
				deps, e := f.ImportedLibraries()
				if e != nil {
					return image{}, e
				}
				linux := false
				for _, dep := range deps {
					if dep == "libc.so.6" || strings.HasPrefix(dep, "libc.musl-") {
						linux = true
					}
				}
				if !linux {
					return image{}, fmt.Errorf("ELF OS ABI is generic and Linux libc evidence is missing")
				}
			}
			syms, e := f.DynamicSymbols()
			if e != nil {
				return image{}, e
			}
			var names []string
			for _, s := range syms {
				if s.Section != elf.SHN_UNDEF && elf.ST_BIND(s.Info) != elf.STB_LOCAL {
					names = append(names, s.Name)
				}
			}
			return image{"linux", []string{arch}, roles(names), map[string][]string{arch: names}}, nil
		}
	}
	cpu := map[macho.Cpu]string{macho.CpuAmd64: "amd64", macho.CpuArm64: "arm64"}
	if f, e := macho.NewFatFile(r); e == nil {
		result := image{os: "darwin", exports: map[string][]string{}}
		for i, a := range f.Arches {
			if cpu[a.Cpu] == "" || a.Type != macho.TypeDylib {
				return image{}, fmt.Errorf("unsupported Mach-O slice %v", a.Cpu)
			}
			names, e := machExports(a.File)
			rs := roles(names)
			result.exports[cpu[a.Cpu]] = names
			if e != nil {
				return image{}, e
			}
			if i > 0 && strings.Join(rs, ",") != strings.Join(result.roles, ",") {
				return image{}, fmt.Errorf("inconsistent factory exports across slices")
			}
			result.arches = append(result.arches, cpu[a.Cpu])
			result.roles = rs
		}
		return result, nil
	}
	if f, e := macho.NewFile(r); e == nil && f.Type == macho.TypeDylib {
		if f.Cpu == macho.Cpu386 {
			return image{}, errUnsupported32Bit
		}
		if cpu[f.Cpu] != "" {
			names, e := machExports(f)
			return image{"darwin", []string{cpu[f.Cpu]}, roles(names), map[string][]string{cpu[f.Cpu]: names}}, e
		}
	}
	if f, e := pe.NewFile(r); e == nil && f.Characteristics&pe.IMAGE_FILE_DLL != 0 {
		if f.Machine == pe.IMAGE_FILE_MACHINE_I386 {
			return image{}, errUnsupported32Bit
		}
		if f.Machine == pe.IMAGE_FILE_MACHINE_AMD64 {
			names, e := peExports(f, raw)
			return image{"windows", []string{"amd64"}, roles(names), map[string][]string{"amd64": names}}, e
		}
	}
	return image{}, fmt.Errorf("unsupported native shared-library format or architecture")
}

func peExports(f *pe.File, raw []byte) ([]string, error) {
	opt, ok := f.OptionalHeader.(*pe.OptionalHeader64)
	if !ok {
		return nil, fmt.Errorf("expected PE32+")
	}
	d := opt.DataDirectory[0]
	if d.Size == 0 {
		return nil, nil
	}
	// Translate an RVA only into file-backed section data; guard against truncated input.
	at := func(rva uint32) ([]byte, error) {
		for _, s := range f.Sections {
			if rva < s.VirtualAddress {
				continue
			}
			delta := uint64(rva - s.VirtualAddress)
			end := uint64(s.Offset) + uint64(s.Size)
			if delta < uint64(s.Size) && end <= uint64(len(raw)) {
				return raw[uint64(s.Offset)+delta : end], nil
			}
		}
		return nil, fmt.Errorf("unmapped PE export RVA %x", rva)
	}
	h, e := at(d.VirtualAddress)
	if e != nil {
		return nil, e
	}
	if len(h) < 40 {
		return nil, fmt.Errorf("truncated PE export directory")
	}
	count := binary.LittleEndian.Uint32(h[24:])
	if count == 0 {
		return nil, nil
	}
	ns, e := at(binary.LittleEndian.Uint32(h[32:]))
	if e != nil {
		return nil, e
	}
	if uint64(count)*4 > uint64(len(ns)) {
		return nil, fmt.Errorf("truncated PE name table")
	}
	var names []string
	for i := uint32(0); i < count; i++ {
		b, e := at(binary.LittleEndian.Uint32(ns[uint64(i)*4:]))
		if e != nil {
			return nil, e
		}
		n := bytes.IndexByte(b, 0)
		if n < 0 {
			return nil, fmt.Errorf("unterminated PE export name")
		}
		names = append(names, string(b[:n]))
	}
	return names, nil
}

// Exports returns the dlsym/GetProcAddress names for a verified target slice.
func Exports(path, target string) ([]string, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	im, err := inspectImage(raw)
	if err != nil {
		return nil, err
	}
	osname, arch, _ := strings.Cut(target, "-")
	if im.os != osname || im.exports[arch] == nil {
		return nil, fmt.Errorf("%s: missing target %s", path, target)
	}
	return im.exports[arch], nil
}
