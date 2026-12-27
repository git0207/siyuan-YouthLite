// SPDX-License-Identifier: AGPL-3.0-or-later

package ledgermerge

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
)

func ledgerSample(t *testing.T, entries ...string) []byte {
	t.Helper()
	var ids, values, amounts []any
	for _, entry := range entries {
		id := entry[:1]
		ids = append(ids, id)
		values = append(values, map[string]any{"blockID": id, "block": map[string]any{"content": id}})
		amounts = append(amounts, map[string]any{"blockID": id, "number": map[string]any{"content": json.Number(entry[1:])}})
	}
	table := map[string]any{"id": "book", "keyValues": []any{
		map[string]any{"key": map[string]string{"type": "block", "id": "name"}, "values": values},
		map[string]any{"key": map[string]string{"type": "number", "id": "money"}, "values": amounts},
	}, "views": []any{map[string]any{"itemIds": ids, "groups": []any{map[string]any{"groupItemIds": ids}}}}}
	b, err := json.Marshal(table)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func editLedger(t *testing.T, raw []byte, edit func(map[string]any)) []byte {
	t.Helper()
	var doc map[string]any
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	if err := decoder.Decode(&doc); err != nil {
		t.Fatal(err)
	}
	edit(doc)
	b, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func setDisplayMetadata(doc map[string]any) {
	columns := doc["keyValues"].([]any)
	amountKey := columns[1].(map[string]any)["key"].(map[string]any)
	amountKey["numberFormat"] = "CNY"
	view := doc["views"].([]any)[0].(map[string]any)
	view["name"] = "支出表格"
	view["calendar"] = map[string]any{"columns": []any{map[string]any{"id": "money", "hidden": false}}}
}

func TestLocalDisplayMetadataMergesWithRemoteRows(t *testing.T) {
	base := ledgerSample(t, "a10", "b20")
	local := editLedger(t, ledgerSample(t, "a11", "b20"), setDisplayMetadata)
	remote := ledgerSample(t, "a10", "b21", "c18.55")
	got, conflicts, err := mergeLedger(base, local, remote, "")
	want := editLedger(t, ledgerSample(t, "a11", "b21", "c18.55"), setDisplayMetadata)
	if err != nil || len(conflicts) != 0 || string(got) != string(want) {
		t.Fatalf("local display metadata merge: %s %v %v", got, conflicts, err)
	}
	again, _, err := mergeLedger(base, got, remote, "")
	if err != nil || string(again) != string(got) {
		t.Fatal("repeated merge changed merged display metadata or rows")
	}
}

func TestRemoteDisplayMetadataMergesWithLocalRows(t *testing.T) {
	base := ledgerSample(t, "a10", "b20")
	local := ledgerSample(t, "a11", "b20")
	remote := editLedger(t, ledgerSample(t, "a10", "b21"), setDisplayMetadata)
	got, conflicts, err := mergeLedger(base, local, remote, "")
	want := editLedger(t, ledgerSample(t, "a11", "b21"), setDisplayMetadata)
	if err != nil || len(conflicts) != 0 || string(got) != string(want) {
		t.Fatalf("remote display metadata merge: %s %v %v", got, conflicts, err)
	}
}

func TestSameDisplayMetadataChangeOnBothSides(t *testing.T) {
	base := ledgerSample(t, "a10", "b20")
	local := editLedger(t, ledgerSample(t, "a11", "b20"), setDisplayMetadata)
	remote := editLedger(t, ledgerSample(t, "a10", "b21"), setDisplayMetadata)
	got, conflicts, err := mergeLedger(base, local, remote, "")
	want := editLedger(t, ledgerSample(t, "a11", "b21"), setDisplayMetadata)
	if err != nil || len(conflicts) != 0 || string(got) != string(want) {
		t.Fatalf("identical display metadata merge: %s %v %v", got, conflicts, err)
	}
}

func TestConflictingDisplayMetadataStillRejected(t *testing.T) {
	base := ledgerSample(t, "a10", "b20")
	local := editLedger(t, ledgerSample(t, "a11", "b20"), func(doc map[string]any) {
		setDisplayMetadata(doc)
	})
	remote := editLedger(t, ledgerSample(t, "a10", "b21"), func(doc map[string]any) {
		setDisplayMetadata(doc)
		doc["keyValues"].([]any)[1].(map[string]any)["key"].(map[string]any)["numberFormat"] = "USD"
	})
	got, conflicts, err := mergeLedger(base, local, remote, "")
	if err == nil || got != nil || len(conflicts) != 0 {
		t.Fatalf("conflicting display metadata was accepted: %s %v %v", got, conflicts, err)
	}
}

func TestChangedLedgerShapeStillRejected(t *testing.T) {
	base := ledgerSample(t, "a10", "b20")
	local := editLedger(t, ledgerSample(t, "a11", "b20"), func(doc map[string]any) {
		setDisplayMetadata(doc)
		columns := doc["keyValues"].([]any)
		values := columns[1].(map[string]any)["values"].([]any)
		extraValues := make([]any, len(values))
		for i, value := range values {
			extraValues[i] = map[string]any{
				"blockID": value.(map[string]any)["blockID"],
				"number":  map[string]any{"content": json.Number("1")},
			}
		}
		doc["keyValues"] = append(columns, map[string]any{
			"key":    map[string]any{"id": "extra", "type": "number"},
			"values": extraValues,
		})
	})
	remote := ledgerSample(t, "a10", "b21")
	got, conflicts, err := mergeLedger(base, local, remote, "")
	if err == nil || got != nil || len(conflicts) != 0 {
		t.Fatalf("changed ledger shape was accepted: %s %v %v", got, conflicts, err)
	}
}

func TestIndependentEntries(t *testing.T) {
	base := ledgerSample(t, "a10", "b20")
	local := ledgerSample(t, "a11", "b20", "c18.55")
	remote := ledgerSample(t, "a10", "b21", "d23.65")
	merged, conflicts, err := mergeLedger(base, local, remote, "")
	if err != nil || len(conflicts) != 0 || string(merged) != string(ledgerSample(t, "a11", "b21", "c18.55", "d23.65")) {
		t.Fatalf("merge: %s %v %v", merged, conflicts, err)
	}
	again, _, err := mergeLedger(base, merged, remote, "")
	if err != nil || string(again) != string(merged) {
		t.Fatal("repeated merge changed data")
	}
}

func TestSameEntryRequiresDecision(t *testing.T) {
	base := ledgerSample(t, "a10", "b20")
	local := ledgerSample(t, "a11", "b20", "c30")
	remote := ledgerSample(t, "a12", "b20", "d40")
	for _, other := range [][]byte{remote, ledgerSample(t, "b20")} {
		got, conflicts, err := mergeLedger(base, local, other, "")
		if err != nil || got != nil || len(conflicts) != 1 || conflicts[0] != "a" {
			t.Fatalf("expected blocked conflict: %v %v", conflicts, err)
		}
	}
	got, _, err := mergeLedger(base, local, remote, "remote")
	if err != nil || string(got) != string(ledgerSample(t, "a12", "b20", "c30", "d40")) {
		t.Fatal("resolution discarded independent edits")
	}
}

func TestConflictingRowUsesLocalDecision(t *testing.T) {
	base := ledgerSample(t, "a10", "b20")
	local := ledgerSample(t, "a11", "b20", "c30")
	remote := ledgerSample(t, "a12", "b20", "d40")
	got, conflicts, err := mergeLedger(base, local, remote, "local")
	if err != nil || len(conflicts) != 1 || string(got) != string(ledgerSample(t, "a11", "b20", "c30", "d40")) {
		t.Fatalf("local decision: %v %v %v", got, conflicts, err)
	}
}

func TestDeleteVersusEditRequiresDecision(t *testing.T) {
	base := ledgerSample(t, "a10", "b20")
	local := ledgerSample(t, "b20")
	remote := ledgerSample(t, "a12", "b20")
	got, conflicts, err := mergeLedger(base, local, remote, "")
	if err != nil || got != nil || len(conflicts) != 1 || conflicts[0] != "a" {
		t.Fatalf("expected blocked deletion conflict: %v %v", conflicts, err)
	}
	got, _, err = mergeLedger(base, local, remote, "local")
	if err != nil || string(got) != string(ledgerSample(t, "b20")) {
		t.Fatal("local decision did not keep deletion")
	}
	got, _, err = mergeLedger(base, local, remote, "remote")
	if err != nil || string(got) != string(ledgerSample(t, "b20", "a12")) {
		t.Fatal("remote decision did not keep edited row")
	}
}

func TestParseLedgerDecisions(t *testing.T) {
	a, b := strings.Repeat("a", 64), strings.Repeat("b", 64)
	got, err := parseLedgerDecisions([]string{"local:" + a, "remote:" + b})
	if err != nil || got[a] != "local" || got[b] != "remote" || len(got) != 2 {
		t.Fatalf("decisions: %v %v", got, err)
	}
	for _, invalid := range []string{
		"", "local", "local:", "local:xyz", "both:" + a, "local:" + a + a,
		"local:" + strings.Repeat("z", 64), "local:" + strings.Repeat("a", 63),
	} {
		if _, err = parseLedgerDecisions([]string{invalid}); err == nil {
			t.Fatalf("accepted invalid decision %q", invalid)
		}
	}
	if _, err = parseLedgerDecisions([]string{"local:" + a, "remote:" + a}); err == nil {
		t.Fatal("accepted two choices for one ticket")
	}
}
