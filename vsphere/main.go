package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"io"
	"net/http"
	"net/url"
	"os"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/vmware/govmomi"
	"github.com/vmware/govmomi/find"
	"github.com/vmware/govmomi/object"
	"github.com/vmware/govmomi/session"
	"github.com/vmware/govmomi/vim25"
	"github.com/vmware/govmomi/vim25/mo"
	"github.com/vmware/govmomi/vim25/soap"
	"github.com/vmware/govmomi/vim25/types"
)

type baseline struct {
	Path, Center, Instance, Guest string
	CPU, Memory                   int32
	Power                         types.VirtualMachinePowerState
}

// Use the same exact keys for writing and decoding.
func (b *baseline) fields() map[string]any {
	return map[string]any{
		"inventoryPath": &b.Path, "vcenterInstanceUuid": &b.Center,
		"instanceUuid": &b.Instance, "guestId": &b.Guest,
		"numCPU": &b.CPU, "memoryMB": &b.Memory, "powerState": &b.Power,
	}
}

var uuidPattern = regexp.MustCompile(`(?i)^[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}$`)

func validUUID(s string) bool {
	return uuidPattern.MatchString(s) && s != "00000000-0000-0000-0000-000000000000"
}

func validPath(s string) bool {
	return utf8.ValidString(s) && path.IsAbs(s) && path.Clean(s) == s &&
		strings.Contains(s[1:], "/vm/") && !strings.ContainsAny(s, `*?[]\`) &&
		!strings.Contains(s+"/", "/.../") &&
		strings.IndexFunc(s, unicode.IsControl) < 0
}

func (b baseline) valid() bool {
	return validPath(b.Path) && validUUID(b.Center) && validUUID(b.Instance) &&
		b.Guest != "" && strings.TrimSpace(b.Guest) == b.Guest &&
		strings.IndexFunc(b.Guest, unicode.IsControl) < 0 &&
		b.CPU > 0 && b.Memory > 0 && slices.Contains(b.Power.Values(), b.Power)
}

const maxSize = 64 << 10

func readBaseline(name string) (baseline, error) {
	var b baseline
	f, err := os.Open(name)
	if err != nil {
		return b, errors.New("cannot open baseline")
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, maxSize+1))
	invalid := errors.New("invalid or incomplete baseline")
	if err != nil || len(data) > maxSize || !utf8.Valid(data) || !decodeFields(data, b.fields()) || !b.valid() {
		return b, invalid
	}
	return b, nil
}

func decodeFields(data []byte, fields map[string]any) bool {
	d := json.NewDecoder(bytes.NewReader(data))
	if tok, err := d.Token(); err != nil || tok != json.Delim('{') {
		return false
	}
	for d.More() {
		tok, err := d.Token()
		key, ok := tok.(string)
		if err != nil || !ok || fields[key] == nil || d.Decode(fields[key]) != nil {
			return false
		}
		delete(fields, key) // Reject duplicates, including escaped spellings.
	}
	tok, err := d.Token()
	return err == nil && tok == json.Delim('}') && len(fields) == 0 && d.Decode(new(any)) == io.EOF
}

func writeBaseline(name string, b baseline) error {
	data, err := json.MarshalIndent(b.fields(), "", "  ")
	if err != nil || !b.valid() || len(data)+1 > maxSize {
		return errors.New("cannot encode baseline")
	}
	return writeExclusive(name, append(data, '\n'))
}

func writeExclusive(name string, data []byte) error {
	f, err := os.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return errors.New("cannot create baseline exclusively")
	}
	_, err = f.Write(data)
	if closeErr := f.Close(); err != nil || closeErr != nil {
		return errors.New("baseline write failed, discard incomplete file")
	}
	return nil
}

func endpoint(raw string) (*url.URL, error) {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil ||
		u.EscapedPath() != "/sdk" || strings.ContainsAny(raw, "?#") || strings.HasSuffix(u.Host, ":") {
		return nil, errors.New("VCENTER_URL must be an HTTPS /sdk URL without credentials, query or fragment")
	}
	if u.Port() != "" {
		if p, err := strconv.ParseUint(u.Port(), 10, 16); err != nil || p == 0 {
			return nil, errors.New("invalid vCenter port")
		}
	}
	return u, nil
}

func live(vmPath string) (b baseline, err error) {
	u, err := endpoint(os.Getenv("VCENTER_URL"))
	if err != nil {
		return b, err
	}
	user, pass := os.Getenv("VCENTER_USERNAME"), os.Getenv("VCENTER_PASSWORD")
	if strings.TrimSpace(user) == "" || pass == "" {
		return b, errors.New("VCENTER_USERNAME and VCENTER_PASSWORD are required")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	transport := soap.NewClient(u, false)
	transport.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	client, err := vim25.NewClient(ctx, transport)
	if err != nil || !client.IsVC() || !validUUID(client.ServiceContent.About.InstanceUuid) {
		return b, errors.New("cannot establish verified vCenter identity")
	}
	c := &govmomi.Client{Client: client, SessionManager: session.NewManager(client)}
	if c.Login(ctx, url.UserPassword(user, pass)) != nil {
		return b, errors.New("vCenter login failed")
	}
	defer func() {
		out, stop := context.WithTimeout(context.Background(), 5*time.Second)
		defer stop()
		if c.Logout(out) != nil {
			err = errors.New("vCenter logout failed")
		}
	}()

	ref, err := object.NewSearchIndex(c.Client).FindByInventoryPath(ctx, vmPath)
	vm, ok := ref.(*object.VirtualMachine)
	if err != nil || !ok || vm == nil {
		return b, errors.New("inventory lookup failed or target is not a VM")
	}
	actual, err := find.InventoryPath(ctx, c.Client, vm.Reference())
	if err != nil || actual != vmPath {
		return b, errors.New("cannot confirm exact VM path")
	}
	props := []string{"config.template", "config.instanceUuid", "config.guestId",
		"config.hardware.numCPU", "config.hardware.memoryMB", "runtime.powerState"}
	var objects []types.ObjectContent
	var m mo.VirtualMachine
	if c.RetrieveOne(ctx, vm.Reference(), props, &objects) != nil ||
		len(objects) != 1 || len(objects[0].PropSet) != len(props) ||
		mo.LoadObjectContent(objects, &m) != nil || m.Config == nil || m.Config.Template {
		return b, errors.New("VM properties unavailable or target is a template")
	}
	cfg := m.Config
	b = baseline{
		Path: actual, Center: c.ServiceContent.About.InstanceUuid, Instance: cfg.InstanceUuid,
		Guest: cfg.GuestId, CPU: cfg.Hardware.NumCPU, Memory: cfg.Hardware.MemoryMB,
		Power: m.Runtime.PowerState,
	}
	if !b.valid() {
		return b, errors.New("invalid VM identity, configuration or power state")
	}
	return b, nil
}

func compare(want, got baseline) ([]string, error) {
	if want.Path != got.Path || want.Center != got.Center || want.Instance != got.Instance {
		return nil, errors.New("baseline and live VM identities differ")
	}
	var drift []string
	if want.Guest != got.Guest {
		drift = append(drift, "guestId")
	}
	if want.CPU != got.CPU {
		drift = append(drift, "hardware.numCPU")
	}
	if want.Memory != got.Memory {
		drift = append(drift, "hardware.memoryMB")
	}
	if want.Power != got.Power {
		drift = append(drift, "runtime.powerState")
	}
	return drift, nil
}

func run(args []string) ([]string, error) {
	usage := errors.New("usage: capture|verify -vm /<datacenter>/vm/<name> -baseline <file>")
	if len(args) == 0 || (args[0] != "capture" && args[0] != "verify") {
		return nil, usage
	}
	fs := flag.NewFlagSet(args[0], flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	vm := fs.String("vm", "", "absolute VM inventory path")
	file := fs.String("baseline", "", "baseline JSON file")
	if fs.Parse(args[1:]) != nil || fs.NArg() != 0 || !validPath(*vm) || strings.TrimSpace(*file) == "" {
		return nil, usage
	}

	var want baseline
	if args[0] == "verify" {
		var err error
		want, err = readBaseline(*file)
		if err != nil {
			return nil, err
		}
		if want.Path != *vm {
			return nil, errors.New("baseline inventory path mismatch")
		}
	}
	got, err := live(*vm)
	if err != nil {
		return nil, err
	}
	if args[0] == "capture" {
		return nil, writeBaseline(*file, got)
	}
	return compare(want, got)
}

func report(out io.Writer, drift []string, err error) int {
	result := map[string]any{"status": "ok"}
	code := 0
	if err != nil {
		result["status"], result["error"], code = "error", err.Error(), 2
	} else if len(drift) > 0 {
		result["status"], result["drift"], code = "drift", drift, 1
	}
	if json.NewEncoder(out).Encode(result) != nil {
		code = 2
	}
	return code
}

func main() {
	drift, err := run(os.Args[1:])
	os.Exit(report(os.Stdout, drift, err))
}
