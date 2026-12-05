package thost

import (
	"testing"

	"github.com/pseudocodes/goctp-gen/internal/header"
)

func TestCheckNativeAPIRejectsReachableTruncatedLayout(t *testing.T) {
	data := header.Model{Structs: []header.Struct{
		{Name: "Wrapper", Fields: []header.Field{{Name: "Inner", Type: "CThostFtdcReqUserLoginSMField"}}},
		{Name: "CThostFtdcReqUserLoginSMField", Fields: []header.Field{{Name: "SMSCode", Type: "TThostFtdcSMSCodeType"}}},
	}}
	api := header.API{Callbacks: []header.Method{{Name: "OnResponse", Params: []header.Parameter{{Name: "r", Type: "Wrapper*"}}}}}
	if e := CheckNativeAPI(data, api, "go2ctp"); e == nil {
		t.Fatal("accepted incompatible nested layout")
	}
	if e := CheckNativeAPI(data, api, "sdk"); e != nil {
		t.Fatal(e)
	}
}
