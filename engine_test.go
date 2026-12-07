package main

import (
	"reflect"
	"strings"
	"testing"
)

func replay(t *testing.T, config Config, trace string) Report {
	t.Helper()
	report, err := simulate(config, trace)
	if err != nil {
		t.Fatal(err)
	}
	var total int
	for _, count := range report.Counts {
		total += count
	}
	if total != len(report.Accesses) {
		t.Fatalf("counts sum to %d for %d accesses", total, len(report.Accesses))
	}
	return report
}

func TestConflictDisappearsAtSameCapacity(t *testing.T) {
	entry, err := example("conflict")
	if err != nil {
		t.Fatal(err)
	}
	initial := replay(t, entry.Config, entry.Trace)
	if initial.Counts[conflict] != 10 || initial.Counts[hit] != 12 || initial.ShadowHits != 22 {
		t.Fatalf("unexpected direct-mapped results: %#v", initial.Counts)
	}
	if miss := initial.Accesses[4]; miss.Outcome != conflict || !miss.ShadowHit ||
		miss.EvictedBlock == nil || *miss.EvictedBlock != "0x14" || miss.Set != 0 || miss.Tag != "0x4" {
		t.Fatalf("expected set 0 conflict that evicts block 0x14, got %+v", miss)
	}

	associative := replay(t, Config{Sets: 2, Ways: 2, LineBytes: 16}, entry.Trace)
	expected := map[Outcome]int{hit: 22, compulsory: 2, capacity: 0, conflict: 0}
	if !reflect.DeepEqual(associative.Counts, expected) || associative.ShadowHits != initial.ShadowHits {
		t.Fatalf("same capacity should remove conflicts: %#v", associative.Counts)
	}
}

func TestCapacityAndLRUEviction(t *testing.T) {
	result := replay(t, Config{Sets: 1, Ways: 2, LineBytes: 16}, "0x00\n0x10\n0x00\n0x20\n0x00\n0x10")
	expected := []Outcome{compulsory, compulsory, hit, compulsory, hit, capacity}
	for index, access := range result.Accesses {
		if access.Outcome != expected[index] {
			t.Fatalf("access %d: got %s want %s", index+1, access.Outcome, expected[index])
		}
		if access.ShadowHit != (access.Outcome == hit) {
			t.Fatalf("fully associative caches with the same capacity disagree at %d", index+1)
		}
	}
	evicted := result.Accesses[3].EvictedBlock
	if evicted == nil || *evicted != "0x1" {
		t.Fatalf("least-recently used block 0x1 should have been evicted, got %v", evicted)
	}
}

func TestActualHitWhenShadowMissesRemainsHit(t *testing.T) {
	entry, err := example("stride")
	if err != nil {
		t.Fatal(err)
	}
	report := replay(t, entry.Config, entry.Trace)
	expected := map[Outcome]int{hit: 38, compulsory: 6, capacity: 4, conflict: 0}
	if !reflect.DeepEqual(report.Counts, expected) || report.ShadowHits != 36 {
		t.Fatalf("unexpected stride outcomes: %#v, %d shadow hits", report.Counts, report.ShadowHits)
	}
	if access := report.Accesses[32]; access.Outcome != hit || access.ShadowHit {
		t.Fatalf("access 33 should hit only in the target: %+v", access)
	}
}

func TestParseHighAddressesAndComments(t *testing.T) {
	report := replay(t, Config{Sets: 1, Ways: 1, LineBytes: 4},
		"\ufeff# hi\r\n18446744073709551615 # maximum\r\n0xFFFFFFFFFFFFFFFC\r\n")
	head := report.Accesses[0]
	if head.Address != "0xffffffffffffffff" || head.Block != "0x3fffffffffffffff" || report.Accesses[1].Outcome != hit {
		t.Fatalf("bad max-address behavior: %+v", report.Accesses)
	}
}

func TestTraceValidation(t *testing.T) {
	for _, test := range []struct {
		trace, message string
	}{
		{"# only comment\n", "at least one"},
		{"0\n-1", "line 2"},
		{"0x10000000000000000", "line 1"},
		{"0x", "line 1"},
		{"0,100", "line 1"},
		{strings.Repeat("1\n", maxAccesses+1), "at most 2048"},
		{strings.Repeat("\n", maxTraceBytes+1), "64 KiB"},
	} {
		_, err := simulate(defaults, test.trace)
		if err == nil || !strings.Contains(err.Error(), test.message) {
			t.Fatalf("wanted %q, got %v", test.message, err)
		}
	}
	if result := replay(t, defaults, strings.Repeat("1\n", maxAccesses)); result.Counts[hit] != maxAccesses-1 {
		t.Fatalf("exactly 2048 accesses should be accepted: %#v", result.Counts)
	}
}

func TestConfigValidation(t *testing.T) {
	for _, config := range []Config{{0, 1, 16}, {129, 1, 16}, {3, 1, 16}, {4, 0, 16}, {4, 17, 16},
		{4, 1, 0}, {4, 1, 12}, {4, 1, 512}} {
		if _, err := simulate(config, "0"); err == nil {
			t.Errorf("accepted %+v", config)
		}
	}
}
