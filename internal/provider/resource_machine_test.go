package provider

import (
	"fmt"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
)

const addr = "orbstack_machine.test"

// Basic lifecycle: create, check every computed attribute, import, destroy.
func TestAccMachine_basic(t *testing.T) {
	name := randName("basic")
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckMachinesDestroyed,
		Steps: []resource.TestStep{
			{
				Config: fmt.Sprintf(`
resource "orbstack_machine" "test" {
  name  = %q
  image = "fedora:44"
}`, name),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(addr, "name", name),
					resource.TestCheckResourceAttr(addr, "image", "fedora:44"),
					resource.TestCheckResourceAttr(addr, "distro", "fedora"),
					resource.TestCheckResourceAttr(addr, "version", "44"),
					resource.TestCheckResourceAttr(addr, "arch", "arm64"),
					resource.TestCheckResourceAttr(addr, "status", "running"),
					resource.TestCheckResourceAttr(addr, "power_state", "running"),
					resource.TestCheckResourceAttr(addr, "isolated", "false"),
					resource.TestCheckResourceAttr(addr, "forward_ssh_agent", "true"),
					resource.TestCheckNoResourceAttr(addr, "cpus"),
					resource.TestCheckNoResourceAttr(addr, "memory_mib"),
					resource.TestCheckNoResourceAttr(addr, "disk_gib"),
					resource.TestMatchResourceAttr(addr, "id", regexp.MustCompile(`^[0-9A-Z]{26}$`)),
					resource.TestMatchResourceAttr(addr, "ip_address", regexp.MustCompile(`^\d+\.\d+\.\d+\.\d+$`)),
					resource.TestMatchResourceAttr(addr, "ipv6_address", regexp.MustCompile(`:`)),
					resource.TestCheckResourceAttr(addr, "dns_name", name+".orb.local"),
					resource.TestCheckResourceAttr(addr, "ssh_host", "orb"),
					resource.TestCheckResourceAttr(addr, "ssh_port", "32222"),
					resource.TestMatchResourceAttr(addr, "ssh_user", regexp.MustCompile(`^.+@`+regexp.QuoteMeta(name)+`$`)),
					resource.TestMatchResourceAttr(addr, "ssh_private_key_file", regexp.MustCompile(`/\.orbstack/ssh/id_ed25519$`)),
					resource.TestMatchResourceAttr(addr, "ssh_config_file", regexp.MustCompile(`/\.orbstack/ssh/config$`)),
					testAccCheckSSH(addr),
				),
			},
			{ResourceName: addr, ImportState: true, ImportStateVerify: true, ImportStateIdFunc: stateAttr(addr, "name"),
				ImportStateVerifyIgnore: []string{"timeouts"}},
			{ResourceName: addr, ImportState: true, ImportStateVerify: true,
				ImportStateVerifyIgnore: []string{"timeouts"}},
		},
	})
}

// In-place updates: limits added, changed and removed; rename; stop and start.
func TestAccMachine_update(t *testing.T) {
	name := randName("upd")
	renamed := name + "-new"
	cfg := func(n, extra string) string {
		return fmt.Sprintf(`
resource "orbstack_machine" "test" {
  name  = %q
  image = "alpine:3.23"
  %s
}`, n, extra)
	}
	noReplace := resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(addr, plancheck.ResourceActionUpdate)}}
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckMachinesDestroyed,
		Steps: []resource.TestStep{
			{Config: cfg(name, ""), Check: resource.TestCheckNoResourceAttr(addr, "cpus")},
			{
				Config: cfg(name, "cpus = 2\n  memory_mib = 1024\n  disk_gib = 4"), ConfigPlanChecks: noReplace,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(addr, "cpus", "2"),
					resource.TestCheckResourceAttr(addr, "memory_mib", "1024"),
					resource.TestCheckResourceAttr(addr, "disk_gib", "4"),
					testAccCheckInMachine(name, []string{"cat", "/sys/fs/cgroup/cpu.max"}, "200000 100000"),
				),
			},
			{
				Config: cfg(name, "cpus = 1\n  memory_mib = 2048"), ConfigPlanChecks: noReplace,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(addr, "cpus", "1"),
					resource.TestCheckResourceAttr(addr, "memory_mib", "2048"),
					resource.TestCheckNoResourceAttr(addr, "disk_gib"),
					testAccCheckInMachine(name, []string{"cat", "/sys/fs/cgroup/cpu.max"}, "100000 100000"),
				),
			},
			{
				Config: cfg(renamed, "power_state = \"stopped\""), ConfigPlanChecks: noReplace,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(addr, "name", renamed),
					resource.TestCheckResourceAttr(addr, "dns_name", renamed+".orb.local"),
					resource.TestCheckResourceAttr(addr, "status", "stopped"),
					resource.TestCheckResourceAttr(addr, "power_state", "stopped"),
					resource.TestCheckResourceAttr(addr, "ip_address", ""),
					resource.TestCheckNoResourceAttr(addr, "cpus"),
				),
			},
			{
				Config: cfg(renamed, "power_state = \"running\""), ConfigPlanChecks: noReplace,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(addr, "status", "running"),
					resource.TestMatchResourceAttr(addr, "ip_address", regexp.MustCompile(`^\d+\.`)),
				),
			},
		},
	})
}

// Everything at creation time: amd64 (Rosetta), custom user, limits, inline cloud-init.
func TestAccMachine_createOptions(t *testing.T) {
	name := randName("opts")
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckMachinesDestroyed,
		Steps: []resource.TestStep{
			{
				Config: fmt.Sprintf(`
resource "orbstack_machine" "test" {
  name       = %q
  image      = "debian:bookworm"
  arch       = "amd64"
  username   = "ansible"
  cpus       = 2
  memory_mib = 1536
  disk_gib   = 8
  cloud_init = <<-EOT
    #cloud-config
    packages:
      - python3
    write_files:
      - path: /etc/tfacc
        content: inline
  EOT
}`, name),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(addr, "arch", "amd64"),
					resource.TestCheckResourceAttr(addr, "username", "ansible"),
					resource.TestCheckResourceAttr(addr, "ssh_user", "ansible@"+name),
					resource.TestCheckResourceAttr(addr, "distro", "debian"),
					resource.TestCheckResourceAttr(addr, "version", "bookworm"),
					resource.TestCheckResourceAttr(addr, "memory_mib", "1536"),
					resource.TestCheckResourceAttr(addr, "disk_gib", "8"),
					testAccCheckInMachine(name, []string{"uname", "-m"}, "x86_64"),
					testAccCheckInMachine(name, []string{"id", "-un"}, "ansible"),
					testAccCheckInMachine(name, []string{"cat", "/etc/tfacc"}, "inline"),
					testAccCheckInMachine(name, []string{"sh", "-c", "cloud-init status | tail -1"}, "status: done"),
					testAccCheckInMachine(name, []string{"sh", "-c", "python3 -c 'print(42)'"}, "42"),
					testAccCheckSSH(addr),
				),
			},
			// No changes on a second plan.
			{RefreshState: true, ExpectNonEmptyPlan: false},
		},
	})
}

func TestAccMachine_cloudInitFile(t *testing.T) {
	name := randName("cif")
	dir := t.TempDir()
	file := filepath.Join(dir, "user-data.yaml")
	if err := os.WriteFile(file, []byte("#cloud-config\nwrite_files:\n  - path: /etc/tfacc\n    content: from-file\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckMachinesDestroyed,
		Steps: []resource.TestStep{
			{
				Config: fmt.Sprintf(`
resource "orbstack_machine" "test" {
  name            = %q
  image           = "ubuntu:noble"
  cloud_init_file = %q
}`, name, file),
				Check: testAccCheckInMachine(name, []string{"cat", "/etc/tfacc"}, "from-file"),
			},
		},
	})
}

func TestAccMachine_isolated(t *testing.T) {
	name := randName("iso")
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "hello"), []byte("mounted"), 0o644); err != nil {
		t.Fatal(err)
	}
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckMachinesDestroyed,
		Steps: []resource.TestStep{
			{
				Config: fmt.Sprintf(`
resource "orbstack_machine" "test" {
  name              = %q
  image             = "alpine:3.23"
  isolated          = true
  isolate_network   = true
  forward_ssh_agent = true
  mounts            = ["%s:/mnt/tfacc"]
}`, name, dir),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(addr, "isolated", "true"),
					resource.TestCheckResourceAttr(addr, "isolate_network", "true"),
					resource.TestCheckResourceAttr(addr, "forward_ssh_agent", "true"),
					testAccCheckInMachine(name, []string{"cat", "/mnt/tfacc/hello"}, "mounted"),
				),
			},
			{RefreshState: true, ExpectNonEmptyPlan: false},
		},
	})
}

// Static IP, domain ports and redirect: at creation, changed, removed; pause.
func TestAccMachine_networkAndPause(t *testing.T) {
	name := randName("net")
	var ip1, ip2, id string
	if os.Getenv(resource.EnvTfAcc) != "" {
		ip1, ip2 = staticIP(t, 201), staticIP(t, 202)
	}
	cfg := func(extra string) string {
		return fmt.Sprintf(`
resource "orbstack_machine" "test" {
  name  = %q
  image = "alpine:3.23"
  %s
}
data "orbstack_machine" "test" {
  name = orbstack_machine.test.id
}`, name, extra)
	}
	inPlace := resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(addr, plancheck.ResourceActionUpdate)}}
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckMachinesDestroyed,
		Steps: []resource.TestStep{
			{
				Config: cfg(fmt.Sprintf("static_ip = %q\n  http_port = 8080\n  https_port = 8443\n  https_redirect = false", ip1)),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(addr, "ip_address", ip1),
					resource.TestCheckResourceAttr(addr, "http_port", "8080"),
					resource.TestCheckResourceAttr(addr, "https_redirect", "false"),
					resource.TestCheckResourceAttr("data.orbstack_machine.test", "static_ip", ip1),
					resource.TestCheckResourceAttr("data.orbstack_machine.test", "https_port", "8443"),
					resource.TestCheckResourceAttrWith(addr, "id", func(v string) error { id = v; return nil }),
				),
			},
			{ResourceName: addr, ImportState: true, ImportStateVerify: true, ImportStateVerifyIgnore: []string{"timeouts"}},
			{
				Config: cfg(fmt.Sprintf("static_ip = %q\n  http_port = 9090\n  https_redirect = true", ip2)), ConfigPlanChecks: inPlace,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(addr, "ip_address", ip2),
					resource.TestCheckResourceAttr(addr, "http_port", "9090"),
					resource.TestCheckNoResourceAttr(addr, "https_port"),
					resource.TestCheckResourceAttr(addr, "https_redirect", "true"),
					resource.TestCheckResourceAttrWith(addr, "id", func(v string) error {
						if v != id {
							return fmt.Errorf("machine was replaced")
						}
						return nil
					}),
				),
			},
			{
				Config: cfg(fmt.Sprintf("static_ip = %q\n  https_redirect = false", ip1)), ConfigPlanChecks: inPlace,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(addr, "ip_address", ip1),
					resource.TestCheckResourceAttr(addr, "https_redirect", "false"),
				),
			},
			{
				Config: cfg(`power_state = "paused"`), ConfigPlanChecks: inPlace,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(addr, "status", "paused"),
					resource.TestCheckResourceAttr(addr, "power_state", "paused"),
					resource.TestCheckNoResourceAttr(addr, "static_ip"),
					resource.TestCheckNoResourceAttr(addr, "http_port"),
					resource.TestCheckNoResourceAttr(addr, "https_redirect"),
				),
			},
			{RefreshState: true, ExpectNonEmptyPlan: false},
			// A setting that needs a restart leaves a paused machine paused.
			{Config: cfg(fmt.Sprintf("power_state = \"paused\"\n  static_ip = %q", ip1)), Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr(addr, "status", "paused"),
				resource.TestCheckResourceAttr(addr, "static_ip", ip1),
			)},
			{Config: cfg(`power_state = "stopped"`), Check: resource.TestCheckResourceAttr(addr, "status", "stopped")},
			{Config: cfg(`power_state = "paused"`), Check: resource.TestCheckResourceAttr(addr, "status", "paused")},
			{Config: cfg(`power_state = "running"`), Check: resource.TestCheckResourceAttr(addr, "status", "running")},
		},
	})
}

// Isolation settings change in place.
func TestAccMachine_isolationInPlace(t *testing.T) {
	name := randName("tog")
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "hello"), []byte("mounted"), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg := func(extra string) string {
		return fmt.Sprintf(`
resource "orbstack_machine" "test" {
  name  = %q
  image = "alpine:3.23"
  %s
}`, name, extra)
	}
	inPlace := resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(addr, plancheck.ResourceActionUpdate)}}
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckMachinesDestroyed,
		Steps: []resource.TestStep{
			{Config: cfg(""), Check: resource.TestCheckResourceAttr(addr, "forward_ssh_agent", "true")},
			{
				Config: cfg(fmt.Sprintf("isolated = true\n  isolate_network = true\n  mounts = [\"%s:/mnt/tfacc\"]", dir)), ConfigPlanChecks: inPlace,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(addr, "isolated", "true"),
					resource.TestCheckResourceAttr(addr, "isolate_network", "true"),
					resource.TestCheckResourceAttr(addr, "forward_ssh_agent", "false"),
					testAccCheckInMachine(name, []string{"cat", "/mnt/tfacc/hello"}, "mounted"),
				),
			},
			{
				Config: cfg("isolated = true\n  forward_ssh_agent = true"), ConfigPlanChecks: inPlace,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(addr, "isolate_network", "false"),
					resource.TestCheckResourceAttr(addr, "forward_ssh_agent", "true"),
					testAccCheckInMachine(name, []string{"sh", "-c", "test -e /mnt/tfacc/hello && echo present || echo gone"}, "gone"),
				),
			},
			{
				Config: cfg(""), ConfigPlanChecks: inPlace,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(addr, "isolated", "false"),
					resource.TestCheckResourceAttr(addr, "forward_ssh_agent", "true"),
					testAccCheckInMachine(name, []string{"sh", "-c", "test -d /mnt/mac/Users && echo shared"}, "shared"),
				),
			},
		},
	})
}

// Touch ID sudo (needs PAM, so Ubuntu) and a NixOS configuration file.
func TestAccMachine_touchIDAndNixOS(t *testing.T) {
	ubuntu, nixos := randName("tid"), randName("nix")
	file := filepath.Join(t.TempDir(), "configuration.nix")
	nix := "{ ... }: { imports = [ /etc/nixos/orbstack-defaults.nix ]; environment.etc.tfacc.text = \"from-nix\"; system.stateVersion = \"25.11\"; }\n"
	if err := os.WriteFile(file, []byte(nix), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg := func(touch bool) string {
		return fmt.Sprintf(`
resource "orbstack_machine" "test" {
  name          = %q
  image         = "ubuntu:noble"
  touch_id_sudo = %t
}
resource "orbstack_machine" "nixos" {
  name         = %q
  image        = "nixos:25.11"
  nixos_config = %q
}`, ubuntu, touch, nixos, file)
	}
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckMachinesDestroyed,
		Steps: []resource.TestStep{
			{Config: cfg(true), Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr(addr, "touch_id_sudo", "true"),
				testAccCheckInMachine(nixos, []string{"cat", "/etc/tfacc"}, "from-nix"),
			)},
			{Config: cfg(false), Check: resource.TestCheckResourceAttr(addr, "touch_id_sudo", "false")},
		},
	})
}

// staticIP returns a host address in the machine subnet (the second half of
// network.subnet4).
func staticIP(t *testing.T, host byte) string {
	t.Helper()
	p, err := netip.ParsePrefix(orbConfigT(t)["network.subnet4"])
	if err != nil {
		t.Fatal(err)
	}
	a := p.Masked().Addr().As4()
	a[2]++
	a[3] = host
	return netip.AddrFrom4(a).String()
}

// A machine deleted outside Terraform must be planned for re-creation, not
// break plan or destroy.
func TestAccMachine_disappears(t *testing.T) {
	name := randName("gone")
	cfg := fmt.Sprintf(`
resource "orbstack_machine" "test" {
  name  = %q
  image = "alpine:3.23"
}`, name)
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckMachinesDestroyed,
		Steps: []resource.TestStep{
			{
				Config: cfg,
				Check: func(*terraform.State) error {
					deleteMachineOutsideTerraform(t, name)
					return nil
				},
				ExpectNonEmptyPlan: true,
			},
			{
				Config: cfg,
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
					plancheck.ExpectResourceAction(addr, plancheck.ResourceActionCreate)}},
				Check: resource.TestCheckResourceAttr(addr, "status", "running"),
			},
			{
				// Delete outside Terraform again; destroy must still succeed.
				Config: cfg,
				Check: func(*terraform.State) error {
					deleteMachineOutsideTerraform(t, name)
					return nil
				},
				ExpectNonEmptyPlan: true,
			},
		},
	})
}

// An existing machine with the same name must not be adopted or deleted.
func TestAccMachine_alreadyExists(t *testing.T) {
	name := randName("dup")
	created := false
	resource.Test(t, resource.TestCase{
		PreCheck: func() {
			testAccPreCheck(t)
			cleanupMachine(t, name)
			if out, err := exec.Command("orb", "create", "alpine:3.23", name).CombinedOutput(); err != nil {
				t.Fatalf("orb create: %v: %s", err, out)
			}
			created = true
		},
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: fmt.Sprintf(`
resource "orbstack_machine" "test" {
  name  = %q
  image = "alpine:3.23"
}`, name),
				ExpectError: regexp.MustCompile(`Machine already exists`),
			},
		},
	})
	if !created {
		return // skipped (no TF_ACC)
	}
	if _, err := orbInfoT(name); err != nil {
		t.Fatalf("pre-existing machine was removed: %v", err)
	}
}

// A failing cloud-init or bad image must not leave an orphaned machine.
func TestAccMachine_createFailures(t *testing.T) {
	name := randName("fail")
	cleanupMachine(t, name)
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckMachinesDestroyed,
		Steps: []resource.TestStep{
			{
				Config: fmt.Sprintf(`
resource "orbstack_machine" "test" {
  name  = %q
  image = "fedora:99"
}`, name),
				ExpectError: regexp.MustCompile(`image not found`),
			},
		},
	})
	if os.Getenv(resource.EnvTfAcc) == "" {
		return
	}
	for _, n := range orbMachineNames(t) {
		if n == name {
			t.Fatalf("machine %s left behind after failed create", name)
		}
	}
}

// power_state = stopped at creation.
func TestAccMachine_createStopped(t *testing.T) {
	name := randName("stop")
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckMachinesDestroyed,
		Steps: []resource.TestStep{
			{
				Config: fmt.Sprintf(`
resource "orbstack_machine" "test" {
  name        = %q
  image       = "alpine:3.23"
  power_state = "stopped"
}`, name),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(addr, "status", "stopped"),
					resource.TestCheckResourceAttr(addr, "ip_address", ""),
				),
			},
			{RefreshState: true, ExpectNonEmptyPlan: false},
		},
	})
}

func TestAccMachine_defaultMachine(t *testing.T) {
	if os.Getenv(resource.EnvTfAcc) == "" {
		t.Skip("acceptance test (TF_ACC not set)")
	}
	prev, _ := exec.Command("orb", "default").Output()
	t.Cleanup(func() {
		if p := strings.TrimSpace(string(prev)); p != "" {
			_ = exec.Command("orb", "default", p).Run()
		}
	})
	a, b := randName("defa"), randName("defb")
	cfg := func(def string) string {
		return fmt.Sprintf(`
resource "orbstack_machine" "a" {
  name            = %q
  image           = "alpine:3.23"
  default_machine = %s
}
resource "orbstack_machine" "b" {
  name            = %q
  image           = "alpine:3.23"
  default_machine = %s
  depends_on      = [orbstack_machine.a]
}`, a, map[bool]string{true: "true", false: "false"}[def == "a"], b, map[bool]string{true: "true", false: "false"}[def == "b"])
	}
	isDefault := func(n string) resource.TestCheckFunc {
		return func(*terraform.State) error {
			out, err := exec.Command("orb", "default").Output()
			if err != nil || strings.TrimSpace(string(out)) != n {
				return fmt.Errorf("default machine is %q, want %q (%v)", strings.TrimSpace(string(out)), n, err)
			}
			return nil
		}
	}
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckMachinesDestroyed,
		Steps: []resource.TestStep{
			{Config: cfg("b"), Check: isDefault(b)},
			{Config: cfg("a"), Check: isDefault(a)},
			{
				// Someone changes the default outside Terraform: drift is detected and fixed.
				PreConfig: func() { _ = exec.Command("orb", "default", b).Run() },
				Config:    cfg("a"),
				Check:     isDefault(a),
			},
		},
	})
}

// Several machines created and destroyed in parallel.
func TestAccMachine_parallel(t *testing.T) {
	prefix := randName("par")
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckMachinesDestroyed,
		Steps: []resource.TestStep{
			{
				Config: fmt.Sprintf(`
resource "orbstack_machine" "test" {
  count = 6
  name  = "%s-${count.index}"
  image = count.index %% 2 == 0 ? "fedora:44" : "debian:bookworm"
  cpus  = 1
}`, prefix),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("orbstack_machine.test.0", "status", "running"),
					resource.TestCheckResourceAttr("orbstack_machine.test.5", "status", "running"),
					resource.TestMatchResourceAttr("orbstack_machine.test.3", "ip_address", regexp.MustCompile(`^\d+\.`)),
				),
			},
		},
	})
}

// Plan-time validation needs no machines.
func TestAccMachine_validation(t *testing.T) {
	cases := map[string]struct{ body, err string }{
		"bad name":          {`name = "bad_name"`, `must start with a letter or digit`},
		"bad arch":          {`name = "pb-tfacc-x"` + "\n" + `arch = "aarch64"`, `value must be one of`},
		"bad power state":   {`name = "pb-tfacc-x"` + "\n" + `power_state = "suspended"`, `value must be one of`},
		"bad static ip":     {`name = "pb-tfacc-x"` + "\n" + `static_ip = "fd00::1"`, `Invalid IPv4 address`},
		"bad port":          {`name = "pb-tfacc-x"` + "\n" + `http_port = 70000`, `must be between`},
		"nixos w/o nixos":   {`name = "pb-tfacc-x"` + "\n" + `nixos_config = "/tmp/x.nix"`, `requires a NixOS image`},
		"mount with comma":  {`name = "pb-tfacc-x"` + "\n" + `isolated = true` + "\n" + `mounts = ["/tmp/a,b"]`, `without commas`},
		"cloud-init twice":  {`name = "pb-tfacc-x"` + "\n" + `cloud_init = "x"` + "\n" + `cloud_init_file = "/tmp/x"`, `cannot be specified when`},
		"isolate w/o iso":   {`name = "pb-tfacc-x"` + "\n" + `isolate_network = true`, `isolate_network requires isolated`},
		"mounts w/o iso":    {`name = "pb-tfacc-x"` + "\n" + `mounts = ["/tmp"]`, `mounts requires isolated`},
		"agent w/o iso":     {`name = "pb-tfacc-x"` + "\n" + `forward_ssh_agent = false`, `forward_ssh_agent requires isolated`},
		"zero cpus":         {`name = "pb-tfacc-x"` + "\n" + `cpus = 0`, `must be at least 1`},
		"too little memory": {`name = "pb-tfacc-x"` + "\n" + `memory_mib = 512`, `must be at least 1024`},
		"bad timeout":       {`name = "pb-tfacc-x"` + "\n" + `timeouts = { create = "soon" }`, `Invalid Attribute Value Time Duration`},
	}
	for desc, c := range cases {
		t.Run(desc, func(t *testing.T) {
			resource.Test(t, resource.TestCase{
				PreCheck:                 func() { testAccPreCheck(t) },
				ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
				Steps: []resource.TestStep{{
					Config:      fmt.Sprintf("resource \"orbstack_machine\" \"test\" {\n%s\n}", c.body),
					PlanOnly:    true,
					ExpectError: regexp.MustCompile(c.err),
				}},
			})
		})
	}
}

// State written by the previous major version (3.1.2 from the registry) must
// keep working without replacing the machine.
func TestAccMachine_upgradeFromV3(t *testing.T) {
	name := randName("upg")
	cfg := fmt.Sprintf(`
resource "orbstack_machine" "test" {
  name  = %q
  image = "alpine:3.23"
}`, name)
	resource.Test(t, resource.TestCase{
		PreCheck:     func() { testAccPreCheck(t) },
		CheckDestroy: testAccCheckMachinesDestroyed,
		Steps: []resource.TestStep{
			{
				ExternalProviders: map[string]resource.ExternalProvider{
					"orbstack": {Source: "robertdebock/orbstack", VersionConstraint: "3.1.2"},
				},
				Config: cfg,
			},
			{
				ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
				Config:                   cfg,
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
					plancheck.ExpectResourceAction(addr, plancheck.ResourceActionNoop)}},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestMatchResourceAttr(addr, "id", regexp.MustCompile(`^[0-9A-Z]{26}$`)),
					resource.TestCheckResourceAttr(addr, "ssh_host", "orb"),
				),
			},
		},
	})
}

func TestAccMachineDataSource(t *testing.T) {
	name := randName("ds")
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckMachinesDestroyed,
		Steps: []resource.TestStep{
			{
				Config: fmt.Sprintf(`
resource "orbstack_machine" "test" {
  name       = %q
  image      = "alpine:3.23"
  memory_mib = 1024
}
data "orbstack_machine" "by_name" {
  name = orbstack_machine.test.name
}
data "orbstack_machine" "by_id" {
  name = orbstack_machine.test.id
}`, name),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttrPair("data.orbstack_machine.by_name", "id", addr, "id"),
					resource.TestCheckResourceAttrPair("data.orbstack_machine.by_name", "ip_address", addr, "ip_address"),
					resource.TestCheckResourceAttrPair("data.orbstack_machine.by_name", "ssh_user", addr, "ssh_user"),
					resource.TestCheckResourceAttrPair("data.orbstack_machine.by_id", "dns_name", addr, "dns_name"),
					resource.TestCheckResourceAttr("data.orbstack_machine.by_name", "memory_mib", "1024"),
					resource.TestCheckResourceAttr("data.orbstack_machine.by_name", "distro", "alpine"),
				),
			},
			{
				Config:      `data "orbstack_machine" "missing" { name = "pb-tfacc-does-not-exist" }`,
				ExpectError: regexp.MustCompile(`Machine not found`),
			},
		},
	})
}

// --- check helpers ---

func stateAttr(resourceAddr, attr string) resource.ImportStateIdFunc {
	return func(s *terraform.State) (string, error) {
		rs, ok := s.RootModule().Resources[resourceAddr]
		if !ok {
			return "", fmt.Errorf("%s not in state", resourceAddr)
		}
		return rs.Primary.Attributes[attr], nil
	}
}

// testAccCheckInMachine runs a command in the machine and compares its output.
func testAccCheckInMachine(name string, cmd []string, want string) resource.TestCheckFunc {
	return func(*terraform.State) error {
		got, err := orbRun(name, cmd...)
		if err != nil {
			return fmt.Errorf("%v in %s: %v: %s", cmd, name, err, got)
		}
		if got != want {
			return fmt.Errorf("%v in %s = %q, want %q", cmd, name, got, want)
		}
		return nil
	}
}

// testAccCheckSSH connects with the ssh_* attributes the way Ansible would.
func testAccCheckSSH(resourceAddr string) resource.TestCheckFunc {
	return func(s *terraform.State) error {
		a := s.RootModule().Resources[resourceAddr].Primary.Attributes
		out, err := exec.Command("ssh", "-F", a["ssh_config_file"], "-i", a["ssh_private_key_file"],
			"-o", "BatchMode=yes", "-o", "StrictHostKeyChecking=no",
			"-l", a["ssh_user"], a["ssh_host"], "sudo", "-n", "hostname").CombinedOutput()
		if err != nil {
			return fmt.Errorf("ssh %s@%s: %v: %s", a["ssh_user"], a["ssh_host"], err, out)
		}
		if got := strings.TrimSpace(string(out)); got != a["name"] {
			return fmt.Errorf("ssh hostname = %q, want %q", got, a["name"])
		}
		return nil
	}
}
