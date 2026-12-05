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
