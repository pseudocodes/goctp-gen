package bindings

import (
	"strings"
	"testing"

	"github.com/pseudocodes/goctp-gen/internal/header"
)

func TestLoginSignatureVariants(t *testing.T) {
	m := header.Method{Name: "ReqUserLogin", Result: "int", Params: []header.Parameter{
		{Name: "req", Type: "CThostFtdcReqUserLoginField*"}, {Name: "id", Type: "int"},
	}}
	base := role{Kind: "Trader", records: map[string]bool{"CThostFtdcReqUserLoginField": true}}
	full := m
	full.Params = append(append([]header.Parameter{}, m.Params...), header.Parameter{Name: "length", Type: loginLength}, header.Parameter{Name: "systemInfo", Type: loginInfo})
	sig, err := base.publicSignature(m, false)
	if err != nil || sig != "ReqUserLogin(req *thost.CThostFtdcReqUserLoginField,id int) int" {
		t.Fatal(sig, err)
	}
	sig, err = base.publicSignature(full, false)
	if err != nil || sig != "ReqUserLogin(req *thost.CThostFtdcReqUserLoginField,id int,length int,systemInfo []byte) int" {
		t.Fatal(sig, err)
	}
	base.API.Methods = []header.Method{m}
	shortShape := base.publicShape()
	base.API.Methods = []header.Method{full}
	if base.publicShape() != shortShape {
		t.Fatal("expected platform-specific login signatures in one module")
	}
	full.Params[3].Type = "SomeOtherBuffer"
	base.API.Methods = []header.Method{full}
	if base.publicShape() == shortShape {
		t.Fatal("unrelated signature mismatch was hidden")
	}
	if _, err = base.publicSignature(full, false); err == nil {
		t.Fatal("unverified buffer accepted")
	}
	base.legacyLoginVariadic = true
	if sig, err = base.publicSignature(m, false); err != nil || !strings.Contains(sig, "...any") {
		t.Fatal("lost existing Go signature", sig, err)
	}
}

func TestLoginTypedefValidation(t *testing.T) {
	api := header.API{Kind: "Trader", Methods: []header.Method{{Name: "ReqUserLogin", Result: "int", Params: []header.Parameter{{Type: "CThostFtdcReqUserLoginField*"}, {Type: "int"}, {Type: loginLength}, {Type: loginInfo}}}}}
	model := header.Model{Types: []header.Type{{Name: loginLength, Base: "int"}, {Name: loginInfo, Base: "char", Length: 273}}}
	if e := validateLoginABI(api, model); e != nil {
		t.Fatal(e)
	}
	model.Types[1].Length = 0
	if e := validateLoginABI(api, model); e == nil {
		t.Fatal("accepted scalar instead of fixed array")
	}
}
