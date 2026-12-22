// SPDX-License-Identifier: AGPL-3.0-or-later

package lanrepo

import (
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
