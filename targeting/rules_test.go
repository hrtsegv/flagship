package targeting

import (
	"encoding/json"
	"testing"
)

func TestRulesEvaluateInOrderAndOwnTheirInput(t *testing.T) {
	input := []Rule{
		{Attribute: "plan", Equals: "free", Enabled: false},
		{Attribute: "country", Equals: "US", Enabled: true},
		{Attribute: "invite", Equals: "", Enabled: true},
	}
	rules, err := NewRules(input...)
	if err != nil {
		t.Fatal(err)
	}
	input[0].Enabled = true
	for _, tc := range []struct {
		attrs map[string]string
		want  bool
	}{
		{map[string]string{"plan": "free", "country": "US"}, false},
		{map[string]string{"country": "US"}, true},
		{map[string]string{"country": "us"}, false},
		{map[string]string{"invite": ""}, true},
		{nil, false},
	} {
		if got := rules.Evaluate(tc.attrs, false); got != tc.want {
			t.Errorf("Evaluate(%v) = %t, want %t", tc.attrs, got, tc.want)
		}
	}
	saved := rules
	if err := json.Unmarshal([]byte("[]"), &rules); err != nil {
		t.Fatal(err)
	}
	if !saved.Evaluate(map[string]string{"country": "US"}, false) || !rules.Evaluate(nil, true) {
		t.Fatal("rule replacement changed an earlier copy or lost the flag default")
	}
}
