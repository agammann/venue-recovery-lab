package main

import "testing"

func TestLifecycle(t *testing.T) {
	// Use different sizes from the CLI so replaying example.json cannot pass.
	start, resized := resources{1, 2048}, resources{3, 6144}
	r := run(start, resized)
	if !r.OK || r.Error != "" || r.Guest != "windows2019srvNext_64Guest" {
		t.Fatalf("lab failed: %+v", r)
	}
	if !r.Snapshot.Created || !r.Snapshot.Reverted || !r.Snapshot.Removed || !r.Destroyed {
		t.Fatalf("incomplete lifecycle: %+v", r)
	}
	check := func(stage string, got *resources, want resources) {
		t.Helper()
		if got == nil || *got != want {
			t.Errorf("%s: got %+v, want %+v", stage, got, want)
		}
	}
	check("baseline", r.Baseline, start)
	check("changed", r.Changed, resized)
	// Pin the observed VPX behavior so a simulator upgrade cannot hide a change.
	check("after revert", r.AfterRevert, resized)
	if r.Method != "explicit_reconfigure" {
		t.Errorf("unexpected restore method %q", r.Method)
	}
	check("restored", r.Restored, start)
}

func TestReadbackMismatch(t *testing.T) {
	want := resources{2, 4096}
	for _, got := range []resources{{4, 4096}, {2, 8192}} {
		if got.check("rollback", want) == nil {
			t.Errorf("accepted drift %+v", got)
		}
	}
}

func TestInvalidResourcesAndNoChange(t *testing.T) {
	start := resources{2, 4096}
	for _, invalid := range []resources{{0, 4096}, {2, -1}, start} {
		for _, r := range []report{run(invalid, start), run(start, invalid)} {
			if r.OK || r.Error == "" || r.Baseline != nil || r.Snapshot.Created {
				t.Errorf("invalid request was not rejected before provisioning: %+v", r)
			}
		}
	}
}
