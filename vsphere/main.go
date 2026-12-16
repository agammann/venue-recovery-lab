package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"time"

	"github.com/vmware/govmomi/find"
	"github.com/vmware/govmomi/object"
	"github.com/vmware/govmomi/simulator"
	"github.com/vmware/govmomi/vim25"
	"github.com/vmware/govmomi/vim25/mo"
	"github.com/vmware/govmomi/vim25/types"
)

const (
	guest      = string(types.VirtualMachineGuestOsIdentifierWindows2019srvNext_64Guest) // Windows Server 2022
	checkpoint = "before-resize"
)

type resources struct {
	CPU int32 `json:"vcpu"`
	RAM int32 `json:"memory_mb"`
}

func (r resources) spec() types.VirtualMachineConfigSpec {
	return types.VirtualMachineConfigSpec{NumCPUs: r.CPU, MemoryMB: int64(r.RAM)}
}

func (r resources) check(stage string, want resources) error {
	if r != want {
		return fmt.Errorf("%s mismatch: read %+v, expected %+v", stage, r, want)
	}
	return nil
}

type report struct {
	Backend     string     `json:"backend"`
	Guest       string     `json:"guest_id"`
	Baseline    *resources `json:"baseline"`
	Changed     *resources `json:"changed"`
	AfterRevert *resources `json:"after_snapshot_revert"`
	Method      string     `json:"resource_restore_method"`
	Restored    *resources `json:"restored"`
	Snapshot    struct {
		Name     string `json:"name"`
		Created  bool   `json:"creation_verified"`
		Reverted bool   `json:"revert_task_completed"`
		Removed  bool   `json:"removal_verified"`
	} `json:"snapshot"`
	Destroyed bool   `json:"vm_removal_verified"`
	Error     string `json:"error"`
	OK        bool   `json:"ok"`
}

func run(initial, target resources) report {
	r := report{Backend: "govmomi simulator.VPX"}
	r.Snapshot.Name = checkpoint
	if initial.CPU <= 0 || initial.RAM <= 0 || target.CPU <= 0 || target.RAM <= 0 || initial == target {
		r.Error = "CPU and memory must be positive and the resize must change resources"
		return r
	}
	// Run owns the ephemeral loopback listener, client and generated inventory.
	model := simulator.VPX()
	model.Cluster, model.Machine = 0, 0
	err := model.Run(func(ctx context.Context, c *vim25.Client) error {
		ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
		defer cancel()
		return r.exercise(ctx, c, initial, target)
	})
	if err != nil {
		r.Error = err.Error()
	}
	r.OK = err == nil
	return r
}

func (r *report) exercise(ctx context.Context, c *vim25.Client, initial, target resources) (err error) {
	f := find.NewFinder(c)
	dc, err := f.DefaultDatacenter(ctx)
	if err != nil {
		return err
	}
	f.SetDatacenter(dc)
	folder, err := f.DefaultFolder(ctx)
	if err != nil {
		return err
	}
	pool, err := f.DefaultResourcePool(ctx)
	if err != nil {
		return err
	}
	ds, err := f.DefaultDatastore(ctx)
	if err != nil {
		return err
	}

	spec := initial.spec()
	spec.Name, spec.GuestId = "venue-windows-lab", guest
	spec.Files = &types.VirtualMachineFileInfo{VmPathName: ds.Path("")}
	task, err := folder.CreateVM(ctx, spec, pool, nil)
	if err != nil {
		return fmt.Errorf("create VM: %w", err)
	}
	info, err := task.WaitForResult(ctx)
	if err != nil {
		return fmt.Errorf("create VM task: %w", err)
	}
	ref, ok := info.Result.(types.ManagedObjectReference)
	if !ok || ref.Type != "VirtualMachine" {
		return errors.New("missing created VM reference")
	}
	vm := object.NewVirtualMachine(c, ref)
	defer func() {
		cleanupErr := destroy(ctx, vm, folder)
		r.Destroyed = cleanupErr == nil
		err = errors.Join(err, cleanupErr)
	}()

	read := func() (*resources, error) {
		var state mo.VirtualMachine
		fields := []string{"config.guestId", "config.hardware.numCPU", "config.hardware.memoryMB"}
		if err := vm.Properties(ctx, ref, fields, &state); err != nil {
			return nil, fmt.Errorf("read config: %w", err)
		}
		if state.Config == nil {
			return nil, errors.New("missing VM configuration")
		}
		r.Guest = state.Config.GuestId
		if r.Guest != guest {
			return nil, fmt.Errorf("unexpected guest ID %q", r.Guest)
		}
		hw := state.Config.Hardware
		return &resources{hw.NumCPU, hw.MemoryMB}, nil
	}

	if r.Baseline, err = read(); err != nil {
		return err
	}
	if err := r.Baseline.check("baseline", initial); err != nil {
		return err
	}
	if err := wait(ctx)(vm.CreateSnapshot(ctx, checkpoint, "", false, false)); err != nil {
		return fmt.Errorf("create snapshot: %w", err)
	}
	defer func() {
		cleanupErr := removeSnapshot(ctx, vm)
		r.Snapshot.Removed = cleanupErr == nil
		err = errors.Join(err, cleanupErr)
	}()
	if _, err := vm.FindSnapshot(ctx, checkpoint); err != nil {
		return fmt.Errorf("verify snapshot: %w", err)
	}
	r.Snapshot.Created = true

	if err := wait(ctx)(vm.Reconfigure(ctx, target.spec())); err != nil {
		return fmt.Errorf("resize: %w", err)
	}
	if r.Changed, err = read(); err != nil {
		return err
	}
	if err := r.Changed.check("resize", target); err != nil {
		return err
	}

	if err := wait(ctx)(vm.RevertToSnapshot(ctx, checkpoint, true)); err != nil {
		return fmt.Errorf("revert: %w", err)
	}
	r.Snapshot.Reverted = true
	if r.AfterRevert, err = read(); err != nil {
		return err
	}

	// VPX can complete the revert task without restoring virtual hardware.
	// Preserve that readback and credit only the operation that restored it.
	if *r.AfterRevert == *r.Baseline {
		r.Method = "snapshot_revert"
		r.Restored = r.AfterRevert
	} else {
		r.Method = "explicit_reconfigure"
		if err := wait(ctx)(vm.Reconfigure(ctx, r.Baseline.spec())); err != nil {
			return fmt.Errorf("restore resources: %w", err)
		}
		if r.Restored, err = read(); err != nil {
			return err
		}
	}
	return r.Restored.check("rollback", *r.Baseline)
}

func wait(ctx context.Context) func(*object.Task, error) error {
	return func(task *object.Task, err error) error {
		if err != nil {
			return err
		}
		return task.Wait(ctx)
	}
}

func removeSnapshot(ctx context.Context, vm *object.VirtualMachine) error {
	if err := wait(ctx)(vm.RemoveSnapshot(ctx, checkpoint, false, nil)); err != nil {
		return fmt.Errorf("remove snapshot: %w", err)
	}
	var state mo.VirtualMachine
	if err := vm.Properties(ctx, vm.Reference(), []string{"snapshot", "rootSnapshot"}, &state); err != nil {
		return fmt.Errorf("verify snapshot removal: %w", err)
	}
	if state.Snapshot != nil || len(state.RootSnapshot) != 0 {
		return errors.New("snapshot still present")
	}
	return nil
}

func destroy(ctx context.Context, vm *object.VirtualMachine, folder *object.Folder) error {
	if err := wait(ctx)(vm.Destroy(ctx)); err != nil {
		return fmt.Errorf("destroy VM: %w", err)
	}
	children, err := folder.Children(ctx)
	if err != nil {
		return fmt.Errorf("verify VM removal: %w", err)
	}
	for _, child := range children {
		if child.Reference() == vm.Reference() {
			return errors.New("VM still in inventory")
		}
	}
	return nil
}

func main() {
	r := run(resources{2, 4096}, resources{4, 8192})
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	if err := enc.Encode(r); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	if !r.OK {
		os.Exit(1)
	}
}
