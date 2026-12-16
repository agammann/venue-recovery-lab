package main

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/vmware/govmomi/simulator"
	"github.com/vmware/govmomi/vim25"
	"github.com/vmware/govmomi/vim25/methods"
	"github.com/vmware/govmomi/vim25/soap"
	"github.com/vmware/govmomi/vim25/types"
)

type snapshotTrace struct {
	soap.RoundTripper
	skipMemoryRestore bool
	steps             []string
	reverted, removed types.ManagedObjectReference
}

func (s *snapshotTrace) RoundTrip(ctx context.Context, req, res soap.HasFault) error {
	if body, ok := req.(*methods.ReconfigVM_TaskBody); ok && s.skipMemoryRestore && s.reverted.Value != "" {
		// An unset memory size leaves VPX at the resized value while CPU is restored.
		body.Req.Spec.MemoryMB = 0
		s.skipMemoryRestore = false
	}
	if err := s.RoundTripper.RoundTrip(ctx, req, res); err != nil {
		return err
	}

	switch body := req.(type) {
	case *methods.ReconfigVM_TaskBody:
		spec := body.Req.Spec
		if spec.NumCPUs != 0 || spec.MemoryMB != 0 {
			s.steps = append(s.steps, "ReconfigVM_Task")
		}
	case *methods.RevertToSnapshot_TaskBody:
		s.steps = append(s.steps, "RevertToSnapshot_Task")
		s.reverted = body.Req.This
	case *methods.RemoveSnapshot_TaskBody:
		s.steps = append(s.steps, "RemoveSnapshot_Task")
		s.removed = body.Req.This
	}
	return nil
}

func (s *snapshotTrace) exercise() (report, error) {
	model := simulator.VPX()
	model.Cluster, model.Machine = 0, 0
	var r report
	err := model.Run(func(ctx context.Context, c *vim25.Client) error {
		ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
		defer cancel()
		s.RoundTripper = c.RoundTripper
		c.RoundTripper = s
		return r.exercise(ctx, c, resources{2, 4096}, resources{4, 8192})
	})
	return r, err
}

func TestRevertBeforeResourceRestore(t *testing.T) {
	var trace snapshotTrace
	_, err := trace.exercise()
	if err != nil {
		t.Fatal(err)
	}

	// VPX retains the resized hardware even after a successful revert.
	want := []string{
		"ReconfigVM_Task", // resize
		"RevertToSnapshot_Task",
		"ReconfigVM_Task", // restore baseline
		"RemoveSnapshot_Task",
	}
	if !slices.Equal(trace.steps, want) {
		t.Fatalf("resource and snapshot requests: got %v, want %v", trace.steps, want)
	}
	if trace.reverted != trace.removed {
		t.Errorf("reverted snapshot %s, removed %s", trace.reverted, trace.removed)
	}
}

func TestPartialRestoreFailsAndCleansUp(t *testing.T) {
	trace := snapshotTrace{skipMemoryRestore: true}
	r, err := trace.exercise()
	if err == nil || !strings.Contains(err.Error(), "rollback mismatch") {
		t.Errorf("expected rollback mismatch, got %v", err)
	}
	want := resources{2, 8192}
	if r.Restored == nil || *r.Restored != want {
		t.Errorf("partial restore: got %+v, want %+v", r.Restored, want)
	}
	if !r.Snapshot.Removed || !r.Destroyed {
		t.Errorf("cleanup after mismatch: snapshot removed=%t, VM destroyed=%t", r.Snapshot.Removed, r.Destroyed)
	}
}
