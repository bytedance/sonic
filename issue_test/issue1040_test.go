package issue_test

import (
	"encoding/json"
	"testing"

	"github.com/bytedance/sonic"
)

func TestUnicodeFieldFolding(t *testing.T) {
	type fields struct {
		S     int
		Sigma int `json:"Σ"`
		I     int
	}
	for _, input := range []string{`{"ſ":1}`, `{"ς":2}`, `{"S":3}`, `{"İ":4}`, `{"\u017f":5}`} {
		var want, got fields
		if err := json.Unmarshal([]byte(input), &want); err != nil {
			t.Fatal(err)
		}
		if err := sonic.ConfigStd.UnmarshalFromString(input, &got); err != nil {
			t.Fatal(err)
		}
		if got != want {
			t.Errorf("%s: got %+v, want %+v", input, got, want)
		}
	}
	var exact struct {
		S    int
		Long int `json:"ſ"`
	}
	if err := sonic.ConfigStd.UnmarshalFromString(`{"ſ":1,"s":2}`, &exact); err != nil || exact.S != 2 || exact.Long != 1 {
		t.Fatalf("exact and folded matches: %+v, %v", exact, err)
	}
	if sonic.APIKind == sonic.UseSonicJSON {
		var strict fields
		if err := (sonic.Config{CaseSensitive: true}).Froze().UnmarshalFromString(`{"ſ":1}`, &strict); err != nil || strict.S != 0 {
			t.Fatalf("case-sensitive match: %+v, %v", strict, err)
		}
	}
}
