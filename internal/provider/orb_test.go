package provider

import (
	"context"
	"errors"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

const infoRunning = `{
  "record": {
    "id": "01M8XK86MYKTQWS0GZEJ0M23VJ",
    "name": "pb-probe",
    "image": {"distro": "fedora", "version": "44", "arch": "amd64", "variant": "cloud"},
    "config": {
      "isolated": false, "forward_ssh_agent": true, "isolate_network": false,
      "default_username": "ansible", "http_port": 0, "https_port": 0,
      "memory_limit_mib": 1024, "cpu_limit": 2, "disk_limit_bytes": 8589934592
    },
    "os_release": {"name": "Fedora Linux", "version_id": "44", "pretty_name": "Fedora Linux 44 (Container Image)"},
    "builtin": false,
    "state": "running"
  },
  "disk_size": 809353216,
  "ip4": "192.168.139.90",
  "ip6": "fd07:b51a:cc66:0:a41c:7bff:fe34:3560"
}`

const infoStopped = `{
  "record": {
    "id": "01M8XK6PNJ4HN2XSG7HFERXAZD",
    "name": "pb-probe",
    "image": {"distro": "fedora", "version": "44", "arch": "arm64", "variant": "default"},
    "config": {"isolated": false, "forward_ssh_agent": true, "isolate_network": false,
      "default_username": "robertdb", "http_port": 0, "https_port": 0},
    "state": "stopped"
  },
  "disk_size": 632008704
}`

func TestParseInfo(t *testing.T) {
	info, err := parseInfo(infoRunning)
	if err != nil {
		t.Fatal(err)
	}
	rec := info.Record
	if rec.ID != "01M8XK86MYKTQWS0GZEJ0M23VJ" || rec.Name != "pb-probe" || rec.State != "running" {
		t.Errorf("unexpected record: %+v", rec)
	}
	if rec.Image != (orbImage{Distro: "fedora", Version: "44", Arch: "amd64", Variant: "cloud"}) {
		t.Errorf("unexpected image: %+v", rec.Image)
	}
	if rec.Config.DefaultUsername != "ansible" || *rec.Config.CPULimit != 2 || *rec.Config.MemoryLimitMiB != 1024 || *rec.Config.DiskLimitBytes != 8<<30 {
		t.Errorf("unexpected config: %+v", rec.Config)
	}
	if info.IP4 != "192.168.139.90" || info.IP6 == "" {
		t.Errorf("unexpected addresses: %q %q", info.IP4, info.IP6)
	}

	info, err = parseInfo(infoStopped)
	if err != nil {
		t.Fatal(err)
	}
	if info.Record.State != "stopped" || info.IP4 != "" || info.Record.Config.CPULimit != nil {
		t.Errorf("unexpected stopped info: %+v", info)
	}
}

const infoIsolated = `{
  "record": {
    "id": "01M8XKC0000000000000000000", "name": "pb-iso",
    "image": {"distro": "alpine", "version": "3.23", "arch": "arm64", "variant": "default"},
    "config": {"isolated": true, "forward_ssh_agent": true, "isolate_network": true,
      "default_username": "robertdb", "http_port": 0, "https_port": 0,
      "mounts": [{"source": "/tmp/src", "destination": "/mnt/tfacc"}]},
    "state": "running"
  },
  "disk_size": 35300000, "ip4": "192.168.139.37", "ip6": "fd07::1"
}`

func TestParseInfoIsolated(t *testing.T) {
	info, err := parseInfo(infoIsolated)
	if err != nil {
		t.Fatal(err)
	}
	c := info.Record.Config
	if !c.Isolated || !c.IsolateNetwork || len(c.Mounts) != 1 || c.Mounts[0] != (orbMount{Source: "/tmp/src", Destination: "/mnt/tfacc"}) {
		t.Errorf("unexpected isolated config: %+v", c)
	}
}

func TestParseInfoNetworking(t *testing.T) {
	info, err := parseInfo(`{"record": {"id": "x", "name": "y", "state": "paused", "config": {
		"static_ip4": "192.168.139.200", "http_port": 8080, "https_port": 0,
		"https_redirect": false, "touch_id_sudo": true}}}`)
	if err != nil {
		t.Fatal(err)
	}
	c := info.Record.Config
	if c.StaticIP4 != "192.168.139.200" || *c.HTTPPort != 8080 || c.HTTPSRedirect == nil || *c.HTTPSRedirect || !c.TouchIDSudo {
		t.Errorf("unexpected config: %+v", c)
	}
}

func TestChangedSettings(t *testing.T) {
	state := MachineModel{
		Isolated: types.BoolValue(false), IsolateNetwork: types.BoolValue(false), ForwardSSHAgent: types.BoolValue(true),
		Mounts: types.ListNull(types.StringType), TouchIDSudo: types.BoolValue(false),
		StaticIP: types.StringValue("192.168.139.200"), HTTPSRedirect: types.BoolValue(true), HTTPPort: types.Int64Value(80),
	}
	plan := state
	plan.StaticIP, plan.HTTPSRedirect, plan.HTTPPort = types.StringNull(), types.BoolNull(), types.Int64Null()
	plan.Isolated, plan.ForwardSSHAgent = types.BoolValue(true), types.BoolUnknown()
	got, diags := changedSettings(context.Background(), plan, state)
	want := []machineSetting{
		{"http_port", "0"}, {"https_redirect", "default"}, {"ip4", ""},
		{"isolated", "true"}, {"isolate_network", "false"}, {"forward_ssh_agent", "false"},
	}
	if diags.HasError() || !reflect.DeepEqual(got, want) {
		t.Errorf("changedSettings = %v (%v), want %v", got, diags, want)
	}
}

func TestMountAndNixOSPaths(t *testing.T) {
	home, _ := os.UserHomeDir()
	if got, err := absMount("~/x:/work"); err != nil || got != home+"/x:/work" {
		t.Errorf("absMount = %q, %v", got, err)
	}
	if got := nixosConfigArg("/a/flake.nix#host"); got != "/a/flake.nix#host" {
		t.Errorf("nixosConfigArg = %q", got)
	}
}

func TestProxyRedacted(t *testing.T) {
	secret := "http://u:pw@proxy:3128"
	err := &orbError{Args: []string{"config", "set", "network_proxy", secret}, Stderr: "bad " + secret, Err: errors.New("x")}
	if strings.Contains(err.Error(), "pw") {
		t.Errorf("credentials in %q", err)
	}
}

func TestParseInfoInvalid(t *testing.T) {
	for _, in := range []string{"", "not json", "{}", `{"record": {}}`} {
		if _, err := parseInfo(in); err == nil {
			t.Errorf("parseInfo(%q): expected error", in)
		}
	}
}

func TestErrorClassification(t *testing.T) {
	base := errors.New("exit status 1")
	cases := []struct {
		stderr              string
		notFound, transient bool
	}{
		{"[-32098] machine not found: 'pb-missing'\n", true, false},
		{"[-32098] create 'pb-x': machine already exists: 'pb-x'\n", false, false},
		{"[-32098] create 'pb-x': make rootfs: image not found: {fedora 99 arm64 default}\n", false, false},
		{"[-32603] Post \"http://sconrpc\": EOF\n", false, true},
		{"[-32098] no machines found\n", false, false},
	}
	for _, c := range cases {
		err := &orbError{Args: []string{"info"}, Stderr: c.stderr, Err: base}
		if got := isNotFound(err); got != c.notFound {
			t.Errorf("isNotFound(%q) = %v", c.stderr, got)
		}
		if got := isTransient(err); got != c.transient {
			t.Errorf("isTransient(%q) = %v", c.stderr, got)
		}
	}
	if isNotFound(nil) || isNotFound(base) || isTransient(base) {
		t.Error("plain errors must not be classified")
	}
	if !isNotFound(errMachineNotFound) {
		t.Error("errMachineNotFound must be not-found")
	}
}

func TestCreateArgs(t *testing.T) {
	got := createArgs{Name: "pb-a", Image: "fedora:44"}.args()
	if want := []string{"create", "fedora:44", "pb-a"}; !reflect.DeepEqual(got, want) {
		t.Errorf("minimal args = %v, want %v", got, want)
	}

	got = createArgs{
		Name: "pb-b", Image: "debian:bookworm", Arch: "amd64", Username: "ansible",
		UserDataFile: "/tmp/ci.yaml", CPUs: 2, MemoryMiB: 2048, DiskGiB: 16,
		Isolated: true, IsolateNetwork: true, ForwardSSHAgent: true,
		Mounts: []string{"/src", "/a:/b"},
	}.args()
	want := []string{"create", "--arch", "amd64", "--user", "ansible", "--user-data", "/tmp/ci.yaml",
		"--cpus", "2", "--memory", "2048", "--disk", "16", "--isolated", "--isolate-network",
		"--forward-ssh-agent", "--mount", "/src", "--mount", "/a:/b", "debian:bookworm", "pb-b"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("full args =\n %v\nwant\n %v", got, want)
	}
}

func TestMachineNameRegexp(t *testing.T) {
	for _, ok := range []string{"pb-a1", "Fedora44", "pb.dot", "a1", "x-y.z"} {
		if !machineNameRegexp.MatchString(ok) {
			t.Errorf("%q should be valid", ok)
		}
	}
	for _, bad := range []string{"", "a", "-a", ".a", "a_b", "a b", "a!"} {
		if machineNameRegexp.MatchString(bad) {
			t.Errorf("%q should be invalid", bad)
		}
	}
}

func TestOptionalInt(t *testing.T) {
	v := int64(8 << 30)
	if got := optionalInt(&v, 1<<30); got.ValueInt64() != 8 {
		t.Errorf("got %v", got)
	}
	zero := int64(0)
	if !optionalInt(&zero, 1).IsNull() || !optionalInt(nil, 1).IsNull() {
		t.Error("nil and 0 must be null (unlimited)")
	}
}

func TestDurationOr(t *testing.T) {
	if durationOr("", time.Minute) != time.Minute || durationOr("bogus", time.Minute) != time.Minute || durationOr("-5m", time.Minute) != time.Minute {
		t.Error("invalid input must fall back to the default")
	}
	if durationOr("30m", time.Minute) != 30*time.Minute {
		t.Error("valid duration not parsed")
	}
}

func TestPowerState(t *testing.T) {
	for in, want := range map[string]string{"running": "running", "provisioning": "running", "stopped": "stopped", "paused": "paused"} {
		if got := powerState(in); got != want {
			t.Errorf("powerState(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestParseOrbConfig(t *testing.T) {
	m := parseOrbConfig("cpu: 8\nk8s.tls_san: \nnetwork.subnet4: 192.168.138.0/23\nnetwork.proxy.exclude: a:b\n\ngarbage\n")
	want := map[string]string{"cpu": "8", "k8s.tls_san": "", "network.subnet4": "192.168.138.0/23", "network.proxy.exclude": "a:b"}
	if !reflect.DeepEqual(m, want) {
		t.Errorf("parseOrbConfig = %v, want %v", m, want)
	}
	if readInt(m, "cpu").ValueInt64() != 8 || !readInt(m, "k8s.tls_san").IsNull() || !readBool(m, "missing").IsNull() {
		t.Error("read helpers")
	}
}

func TestRestartRequested(t *testing.T) {
	if !restartRequested("Restart OrbStack with \"orb stop\" to apply changes.\n") || restartRequested("") {
		t.Error("restartRequested")
	}
}

func TestCIDRValidator(t *testing.T) {
	for in, ok := range map[string]bool{"192.168.138.0/23": true, "10.0.0.0/8": true, "10.0.0.1": false, "fd00::/64": false, "x": false} {
		req := validator.StringRequest{ConfigValue: types.StringValue(in)}
		resp := &validator.StringResponse{}
		cidrValidator{}.ValidateString(context.Background(), req, resp)
		if resp.Diagnostics.HasError() == ok {
			t.Errorf("cidr %q: error=%v", in, resp.Diagnostics.HasError())
		}
	}
}
