package header

import (
	"strings"
	"testing"
)

const testClasses = `#include "ThostFtdcUserApiStruct.h"
class CThostFtdcMdSpi {
public:
virtual void OnOne(int n) {};
virtual void OnTwo(bool b) {};
};
class MD_API_EXPORT CThostFtdcMdApi {
public:
static const char * GetApiVersion();
virtual int Subscribe(char * pp[], int count) = 0;
virtual void Topic(int mode, int seq=1) = 0;
protected:
~CThostFtdcMdApi() {};
};
`

func TestAPIOrderAndTypes(t *testing.T) {
	a, e := ParseAPI([]byte(testClasses), "linux-amd64", "Md")
	if e != nil {
		t.Fatal(e)
	}
	if len(a.Static) != 1 || len(a.Methods) != 2 || a.Static[0].Result != "constchar*" || a.Methods[0].Params[0].Type != "char**" || a.Methods[1].Params[1].Default != "1" || a.Callbacks[1].Name != "OnTwo" {
		t.Fatal(a)
	}
}
func TestUnknownClassLayoutFails(t *testing.T) {
	for _, change := range [][2]string{{"public:", "public: int data;"}, {"OnTwo", "OnOne"}, {"protected:", "protected: virtual void Extra() = 0;"}, {"CThostFtdcMdSpi {", "CThostFtdcMdSpi : public Other {"}, {"~CThostFtdcMdApi", "virtual ~CThostFtdcMdApi"}} {
		s := strings.Replace(testClasses, change[0], change[1], 1)
		if _, e := ParseAPI([]byte(s), "linux-amd64", "Md"); e == nil {
			t.Fatalf("accepted %q", change[1])
		}
	}
}

func TestParseAPINamespaceAndMiniMacros(t *testing.T) {
	sopt := `#include "ThostFtdcUserApiStruct.h"
namespace ctp_sopt {
class CThostFtdcMdSpi { public: virtual void OnPing(int n) {}; };
class MD_API_EXPORT CThostFtdcMdApi {
public:
	static CThostFtdcMdApi *CreateFtdcMdApi(const char *pszFlowPath = "");
	static const char *GetApiVersion();
	virtual void Release() = 0;
	virtual void RegisterSpi(CThostFtdcMdSpi *pSpi) = 0;
};
}
`
	a, err := ParseAPI([]byte(sopt), "linux-amd64", "Md")
	if err != nil {
		t.Fatal(err)
	}
	if a.Namespace != "ctp_sopt" || len(a.Static) != 2 || len(a.Methods) != 2 {
		t.Fatalf("unexpected SOPT API: %+v", a)
	}

	mini := `#include "ThostFtdcUserApiStruct.h"
#ifdef TRADER_API_EXPORT
#define TRADER_API_DLL_EXPORT __attribute__ ((visibility("default")))
#else
#define TRADER_API_DLL_EXPORT
#endif
#define QRY_ERROR_NONE 0
#define QRY_ERROR_REQUEST -6
class CThostFtdcTraderSpi { public: virtual void OnFrontConnected() {}; };
class TRADER_API_DLL_EXPORT CThostFtdcTraderApi {
public:
	static CThostFtdcTraderApi *CreateFtdcTraderApi(const char *pszFlowPath = "");
	static const char *GetApiVersion();
	virtual void Release() = 0;
	virtual void Init(bool bContinuous = false) = 0;
	virtual void RegisterSpi(CThostFtdcTraderSpi *pSpi) = 0;
	virtual int SubscribeFlowCtrlWarning(char *ppTraderID[], int nCount) = 0;
};
`
	m, err := ParseAPI([]byte(mini), "linux-amd64", "Trader")
	if err != nil {
		t.Fatal(err)
	}
	if m.Namespace != "" || len(m.Methods) != 4 || m.Methods[1].Params[0].Default != "false" || m.Methods[3].Params[0].Type != "char**" {
		t.Fatalf("unexpected Mini API: %+v", m)
	}
}
