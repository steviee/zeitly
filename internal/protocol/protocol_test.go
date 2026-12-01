package protocol

import (
	"encoding/json"
	"testing"
)

func TestSyncRoundTrip(t *testing.T) {
	budget := 180
	in := SyncResponse{
		ServerTime: 1764600000,
		Rules: []AccountRules{
			{UID: 1000, Managed: true, PersonID: 1, DailyBudgetMin: nil, ResetHHMM: "04:00"},
			{UID: 1001, Managed: true, PersonID: 2, DailyBudgetMin: &budget, ResetHHMM: "04:00"},
		},
	}
	b, err := json.Marshal(in)
	if err != nil {
		t.Fatal(err)
	}
	var out SyncResponse
	if err := json.Unmarshal(b, &out); err != nil {
		t.Fatal(err)
	}
	if len(out.Rules) != 2 {
		t.Fatalf("rules: got %d, want 2", len(out.Rules))
	}
	if out.Rules[0].DailyBudgetMin != nil {
		t.Errorf("first budget: got %v, want nil", *out.Rules[0].DailyBudgetMin)
	}
	if out.Rules[1].DailyBudgetMin == nil || *out.Rules[1].DailyBudgetMin != 180 {
		t.Errorf("second budget: got %v, want 180", out.Rules[1].DailyBudgetMin)
	}
	if out.Rules[1].ResetHHMM != "04:00" {
		t.Errorf("reset: got %q", out.Rules[1].ResetHHMM)
	}
}

func TestJSONSnakeCase(t *testing.T) {
	b, _ := json.Marshal(AccountRules{UID: 1, ResetHHMM: "04:00"})
	var m map[string]any
	_ = json.Unmarshal(b, &m)
	for _, k := range []string{"uid", "daily_budget_min", "reset_hhmm", "manual_lock_until", "net_countdown_sec"} {
		if _, ok := m[k]; !ok {
			t.Errorf("missing key %q in %s", k, b)
		}
	}
}
