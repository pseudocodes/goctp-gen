package sdk

import (
	"encoding/binary"
	"errors"
	"testing"
)

func TestReleaseVersionAndCompare(t *testing.T) {
	cases := map[string]string{
		"v6.7.13_20250101 10:00:00":       "6.7.13",
		"v3.7.5_P2_CP_20260625 16:32:48.": "3.7.5",
		"V1.7.5":                          "1.7.5",
		"V1.7.7":                          "1.7.7",
		"":                                "",
		"unknown":                         "",
	}
	for in, want := range cases {
		if got := ReleaseVersion(in); got != want {
			t.Errorf("ReleaseVersion(%q) = %q, want %q", in, got, want)
		}
	}
	if compareVersion("1.7.7", "1.7.5") <= 0 || compareVersion("1.7.5", "1.7.7") >= 0 || compareVersion("1.7.7", "1.7.7") != 0 {
		t.Fatal("unexpected compareVersion ordering")
	}
}

func TestInspectImageIgnores32BitELF(t *testing.T) {
	// Minimal valid 32-bit ELF shared object header (ELFCLASS32, ET_DYN, EM_386).
	hdr := make([]byte, 52)
	copy(hdr[0:4], "\x7fELF")
	hdr[4] = 1 // ELFCLASS32
	hdr[5] = 1 // ELFDATA2LSB
	hdr[6] = 1 // EV_CURRENT
	binary.LittleEndian.PutUint16(hdr[16:18], 3)  // ET_DYN
	binary.LittleEndian.PutUint16(hdr[18:20], 3)  // EM_386
	binary.LittleEndian.PutUint32(hdr[20:24], 1)  // EV_CURRENT
	binary.LittleEndian.PutUint16(hdr[40:42], 52) // e_ehsize
	if _, err := inspectImage(hdr); !errors.Is(err, errUnsupported32Bit) {
		t.Fatalf("got err=%v, want errUnsupported32Bit", err)
	}
}

func TestVerifyMergedHeaders(t *testing.T) {
	mdAPI := []byte(`class CThostFtdcMdSpi { public: virtual void OnTick(CThostFtdcTickField *p) {}; };
class CThostFtdcMdApi {
public:
	static CThostFtdcMdApi *CreateFtdcMdApi(const char *pszFlowPath = "");
	static const char *GetApiVersion();
	virtual void Release() = 0;
	virtual void RegisterSpi(CThostFtdcMdSpi *pSpi) = 0;
};`)
	secData := []byte("typedef char TCode[11];\ntypedef int TVol;\n")
	secStruct := []byte("struct CThostFtdcTickField { TCode Code; TVol Vol; };\n")

	// Compatible: primary adds extra constant and extra struct unused by MdApi.
	primData := []byte("typedef char TCode[11];\ntypedef int TVol;\n#define THOST_FTDC_X_New '1'\ntypedef char TExtra;\n")
	primStruct := []byte("struct CThostFtdcTickField { TCode Code; TVol Vol; };\nstruct CThostFtdcTraderOnlyField { TExtra Flag; };\n")
	if err := verifyMergedHeaders(
		map[string][]byte{DataHeader: primData, StructHeader: primStruct},
		map[string][]byte{DataHeader: secData, StructHeader: secStruct},
		map[string][]byte{"Md": mdAPI},
		"linux-amd64", []string{"amd64"},
	); err != nil {
		t.Fatalf("compatible split headers rejected: %v", err)
	}

	// Incompatible: primary changes TCode length used by CThostFtdcTickField.
	badData := []byte("typedef char TCode[21];\ntypedef int TVol;\n")
	if err := verifyMergedHeaders(
		map[string][]byte{DataHeader: badData, StructHeader: primStruct},
		map[string][]byte{DataHeader: secData, StructHeader: secStruct},
		map[string][]byte{"Md": mdAPI},
		"linux-amd64", []string{"amd64"},
	); err == nil {
		t.Fatal("incompatible split type length accepted")
	}

	// Incompatible: primary adds a field to CThostFtdcTickField.
	badStruct := []byte("struct CThostFtdcTickField { TCode Code; TVol Vol; TVol Extra; };\n")
	if err := verifyMergedHeaders(
		map[string][]byte{DataHeader: primData, StructHeader: badStruct},
		map[string][]byte{DataHeader: secData, StructHeader: secStruct},
		map[string][]byte{"Md": mdAPI},
		"linux-amd64", []string{"amd64"},
	); err == nil {
		t.Fatal("incompatible split struct layout accepted")
	}
}

