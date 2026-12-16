package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/vmware/govmomi/vim25/types"
)

func TestCLI(t *testing.T) {
	t.Setenv("VCENTER_URL", "")
	dir := t.TempDir()
	vm := "/" + filepath.Base(dir) + "/vm/" + t.Name()
	if !validPath(vm) {
		t.Fatal("absolute path rejected")
	}
	for _, args := range [][]string{
		nil, {"revert"}, {"capture"}, {"verify", "-vm", vm},
		{"capture", "-baseline", dir},
		{"verify", "-vm", t.Name(), "-baseline", dir},
		{"capture", "-vm", vm, "-baseline", dir, "extra"},
		{"capture", "-vm", vm, "-baseline", dir, "-insecure"},
	} {
		if _, err := run(args); err == nil || !strings.HasPrefix(err.Error(), "usage") {
			t.Errorf("expected usage error for %q", args)
		}
	}
	for _, suffix := range []string{"/", "//", "/..", "/.", "/...", "?", "*", "[", "\n"} {
		if validPath(vm + suffix) {
			t.Errorf("accepted suffix %q", suffix)
		}
	}
	_, err := run([]string{"capture", "-vm", vm, "-baseline", dir})
	if err == nil || !strings.Contains(err.Error(), "VCENTER_URL") {
		t.Fatal("missing endpoint was not rejected")
	}
}

func TestEndpoint(t *testing.T) {
	if _, err := endpoint("https://localhost:443/sdk"); err != nil {
		t.Fatal(err)
	}
	for _, raw := range []string{
		"", "http://localhost/sdk", "https:///sdk", "https://localhost/",
		"https://localhost/sdk/", "https://localhost/sdk?", "https://localhost/sdk#",
		"https://localhost:65536/sdk", "https://" + t.Name() + "@localhost/sdk",
	} {
		if _, err := endpoint(raw); err == nil || strings.Contains(err.Error(), t.Name()) {
			t.Error("invalid endpoint accepted or user info exposed")
		}
	}
}

func TestBaselineFiles(t *testing.T) {
	name := filepath.Join(t.TempDir(), t.Name())
	if _, err := readBaseline(name); err == nil {
		t.Fatal("accepted missing baseline")
	}
	if err := writeExclusive(name, nil); err != nil {
		t.Fatal(err)
	}
	if err := writeExclusive(name, []byte(t.Name())); err == nil {
		t.Fatal("allowed overwrite")
	}
	info, err := os.Stat(name)
	if err != nil || info.Size() != 0 || (runtime.GOOS != "windows" && info.Mode().Perm()&0077 != 0) {
		t.Fatal("expected empty private file")
	}
	for _, input := range []string{"", "{", "null", "[]", "{}", `{"guestId":null}`, strings.Repeat(" ", maxSize+1)} {
		if err := os.WriteFile(name, []byte(input), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := readBaseline(name); err == nil {
			t.Error("accepted malformed or incomplete baseline")
		}
	}
}

func TestStrictField(t *testing.T) {
	var cpu int32
	decode := func(data string) bool {
		return decodeFields([]byte(data), map[string]any{"numCPU": &cpu})
	}
	field, err := json.Marshal(map[string]int{"numCPU": runtime.NumCPU()})
	if err != nil || !decode(string(field)) || int(cpu) != runtime.NumCPU() {
		t.Fatal("CPU field did not round trip")
	}
	for _, input := range []string{
		string(field) + "{}", string(field) + "!", strings.ToLower(string(field)),
		`{"numCPU":""}`, `{"numCPU":0,"extra":0}`, `{"numCPU":0,"num\u0043PU":0}`,
	} {
		if decode(input) {
			t.Errorf("accepted %q", input)
		}
	}
}

func TestComparison(t *testing.T) {
	var guest types.VirtualMachineGuestOsIdentifier
	for field, value := range map[string]baseline{
		"guestId":            {Guest: string(guest.Values()[0])},
		"hardware.numCPU":    {CPU: int32(runtime.NumCPU())},
		"hardware.memoryMB":  {Memory: int32(os.Getpagesize())},
		"runtime.powerState": {Power: types.VirtualMachinePowerStateSuspended},
	} {
		drift, err := compare(baseline{}, value)
		if err != nil || !slices.Equal(drift, []string{field}) {
			t.Errorf("unexpected drift for %s: %v", field, drift)
		}
		checkReport(t, drift, err, 1)
		drift, err = compare(value, value)
		checkReport(t, drift, err, 0)
	}
	for _, value := range []baseline{{Path: t.TempDir()}, {Center: t.Name()}, {Instance: t.Name()}} {
		drift, err := compare(baseline{}, value)
		checkReport(t, drift, err, 2)
	}
}

func checkReport(t *testing.T, drift []string, err error, code int) {
	t.Helper()
	var out bytes.Buffer
	var result struct {
		Status string
		Drift  []string
	}
	if report(&out, drift, err) != code || json.Unmarshal(out.Bytes(), &result) != nil ||
		result.Status != []string{"ok", "drift", "error"}[code] || !slices.Equal(result.Drift, drift) {
		t.Errorf("expected exit %d, got output %s", code, out.String())
	}
}
