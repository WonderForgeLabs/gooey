package control

import (
	"testing"

	"github.com/WonderForgeLabs/gooey/prop"
)

// TestRecordsKindIsOnTheTable pins the lockstep rule for the records row:
// its markup spelling maps to KindRecords, names itself back, and a
// bound []map[string]any is described as one with its rows converted.
func TestRecordsKindIsOnTheTable(t *testing.T) {
	if got := KindOf("records"); got != KindRecords {
		t.Fatalf("KindOf(records) = %v, want KindRecords", got)
	}
	if got := KindRecords.String(); got != "records" {
		t.Fatalf("KindRecords.String() = %q", got)
	}
	h := prop.NewSource([]map[string]any{
		{"Name": "a", "N": 3, "On": true, "F": 1.5},
		{"Name": "b"},
	})
	e := describe("Rows", h)
	if e.Type != KindRecords || e.Value == nil || e.Value.Kind != KindRecords {
		t.Fatalf("describe = %+v, want a records property", e)
	}
	rows := e.Value.Records
	if len(rows) != 2 || rows[0]["Name"].Str != "a" || rows[0]["N"].Int != 3 ||
		!rows[0]["On"].Bool || rows[0]["F"].Float != 1.5 || rows[1]["Name"].Str != "b" {
		t.Fatalf("rows = %+v", rows)
	}
	if !e.Value.Equal(*e.Value) {
		t.Fatal("a records value is not equal to itself")
	}
	other := RecordsValue([]map[string]Value{{"Name": StringValue("z")}})
	if e.Value.Equal(other) {
		t.Fatal("different records compare equal")
	}
}
