package provider

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
)

// The global settings tests change OrbStack's real settings, may restart
// OrbStack (stopping all machines and containers) and start Kubernetes. They
// only run with TF_ACC=1 and TF_ACC_ORBSTACK_GLOBALS=1, and restore every
// setting (and ~/.kube/config) afterwards.
const envGlobals = "TF_ACC_ORBSTACK_GLOBALS"

func globalsPreCheck(t *testing.T) {
	t.Helper()
	if os.Getenv(resource.EnvTfAcc) == "" || os.Getenv(envGlobals) != "1" {
		t.Skipf("set %s=1 and %s=1 to test global settings (changes and restores OrbStack settings, may restart OrbStack)", resource.EnvTfAcc, envGlobals)
	}
	testAccPreCheck(t)
}

func orbConfigT(t *testing.T) map[string]string {
	t.Helper()
	out, err := exec.Command("orb", "config", "show").Output()
	if err != nil {
		t.Fatalf("orb config show: %v", err)
	}
	return parseOrbConfig(string(out))
}

// preserveGlobals snapshots all global settings and restores them when the
// test ends, restarting OrbStack if a restored setting needs it.
func preserveGlobals(t *testing.T) {
	t.Helper()
	before := orbConfigT(t)
	t.Cleanup(func() {
		ctx := context.Background()
		cfg := &ClientConfig{OrbPath: "orb"}
		restoreK8s := before["k8s.enable"]
		if restoreK8s != orbConfigT(t)["k8s.enable"] {
			verb := "stop"
			if restoreK8s == "true" {
				verb = "start"
			}
			if out, err := exec.Command("orb", verb, "k8s").CombinedOutput(); err != nil {
				t.Errorf("restore k8s: %v: %s", err, out)
			}
		}
		want := map[string]string{}
		for k, v := range before {
			if !strings.HasPrefix(k, "machine.") && k != "k8s.enable" {
				want[k] = v
			}
		}
		changed, restart, err := applyOrbConfig(ctx, cfg, want)
		if err != nil {
			t.Errorf("restore settings: %v", err)
		}
		if restart {
			if err := restartOrbStack(ctx, cfg); err != nil {
				t.Errorf("restart after restore: %v", err)
			}
		}
		t.Logf("restored settings: %v (restart: %v)", changed, restart)
		after := orbConfigT(t)
		for k, v := range before {
			if !strings.HasPrefix(k, "machine.") && after[k] != v {
				t.Errorf("setting %s not restored: %q, want %q", k, after[k], v)
			}
		}
	})
}

// preserveKubeconfig restores ~/.kube/config: starting OrbStack's Kubernetes
// switches the current context to "orbstack".
func preserveKubeconfig(t *testing.T) {
	t.Helper()
	path := kubeconfigPath()
	orig, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return
	}
	if err != nil {
		t.Fatal(err)
	}
	fi, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.WriteFile(path, orig, fi.Mode().Perm()); err != nil {
			t.Errorf("restore %s: %v", path, err)
			return
		}
		_ = os.Chtimes(path, fi.ModTime(), fi.ModTime())
	})
}

func flipBool(v string) string { return strconv.FormatBool(v != "true") }

// TestAccGlobals_noop: resources without arguments only read settings, change
// nothing and plan no changes afterwards.
func TestAccGlobals_noop(t *testing.T) {
	globalsPreCheck(t)
	preserveGlobals(t)
	before := orbConfigT(t)
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: `
resource "orbstack_config" "t" {}
resource "orbstack_docker_config" "t" {}
resource "orbstack_network_config" "t" {}
resource "orbstack_machine_config" "t" {}
data "orbstack_k8s_status" "t" {}`,
				Check: resource.ComposeAggregateTestCheckFunc(
					func(*terraform.State) error { return sameSettings(before, orbConfigT(t)) },
					resource.TestCheckResourceAttr("orbstack_config.t", "cpu", before["cpu"]),
					resource.TestCheckResourceAttr("orbstack_config.t", "memory_mib", before["memory_mib"]),
					resource.TestCheckResourceAttr("orbstack_config.t", "rosetta_enabled", before["rosetta"]),
					resource.TestCheckResourceAttr("orbstack_config.t", "status", "running"),
					resource.TestCheckResourceAttr("orbstack_docker_config.t", "node_name", before["docker.node_name"]),
					resource.TestCheckResourceAttr("orbstack_docker_config.t", "status", "running"),
					resource.TestMatchResourceAttr("orbstack_docker_config.t", "docker_endpoint", regexp.MustCompile(`^unix:///.+/\.orbstack/run/docker\.sock$`)),
					resource.TestCheckResourceAttr("orbstack_network_config.t", "ipv4_subnet", before["network.subnet4"]),
					resource.TestCheckResourceAttr("orbstack_machine_config.t", "forward_ports", before["machines.forward_ports"]),
					resource.TestCheckResourceAttr("data.orbstack_k8s_status.t", "enabled", before["k8s.enable"]),
				),
			},
			{
				// Destroying leaves the settings alone.
				Config: `data "orbstack_k8s_status" "t" {}`,
				Check:  func(*terraform.State) error { return sameSettings(before, orbConfigT(t)) },
			},
		},
	})
}

// TestAccGlobals_live changes settings that apply without a restart.
func TestAccGlobals_live(t *testing.T) {
	globalsPreCheck(t)
	preserveGlobals(t)
	c := orbConfigT(t)
	login, bridge, setContext := c["app.start_at_login"], c["network_bridge"], c["docker.set_context"]
	cfg := func(l, b, s string) string {
		return `
resource "orbstack_config" "t" { start_at_login = ` + l + ` }
resource "orbstack_network_config" "t" { bridge_enabled = ` + b + ` }
resource "orbstack_docker_config" "t" { set_context = ` + s + ` }`
	}
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: cfg(flipBool(login), flipBool(bridge), flipBool(setContext)),
				Check: resource.ComposeAggregateTestCheckFunc(
					orbSetting(t, "app.start_at_login", flipBool(login)),
					orbSetting(t, "network_bridge", flipBool(bridge)),
					orbSetting(t, "docker.set_context", flipBool(setContext)),
					resource.TestCheckResourceAttr("orbstack_config.t", "start_at_login", flipBool(login)),
				),
			},
			{
				Config: cfg(login, bridge, setContext),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
					plancheck.ExpectResourceAction("orbstack_config.t", plancheck.ResourceActionUpdate),
				}},
				Check: resource.ComposeAggregateTestCheckFunc(
					orbSetting(t, "app.start_at_login", login),
					orbSetting(t, "network_bridge", bridge),
					orbSetting(t, "docker.set_context", setContext),
				),
			},
		},
	})
}

// TestAccGlobals_restart changes settings that need a restart: once with
// restart = false (only stored), once with a restart (applied).
func TestAccGlobals_restart(t *testing.T) {
	globalsPreCheck(t)
	preserveGlobals(t)
	c := orbConfigT(t)
	cpu, lanForward := c["cpu"], c["machines.forward_ports"]
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: `resource "orbstack_machine_config" "t" {
  forward_ports = ` + flipBool(lanForward) + `
  restart       = false
}`,
				Check: resource.ComposeAggregateTestCheckFunc(
					orbSetting(t, "machines.forward_ports", flipBool(lanForward)),
					resource.TestCheckResourceAttr("orbstack_machine_config.t", "restart", "false"),
				),
			},
			{
				Config: `resource "orbstack_config" "t" { cpu = ` + minus1(cpu) + ` }`,
				Check: resource.ComposeAggregateTestCheckFunc(
					orbSetting(t, "cpu", minus1(cpu)),
					resource.TestCheckResourceAttr("orbstack_config.t", "status", "running"),
					func(*terraform.State) error { return dockerCPUs(minus1(cpu)) },
				),
			},
		},
	})
}

// TestAccGlobals_k8s enables and disables Kubernetes.
func TestAccGlobals_k8s(t *testing.T) {
	cfg := func(enabled bool) string {
		return `
resource "orbstack_k8s_config" "t" { enabled = ` + strconv.FormatBool(enabled) + ` }
data "orbstack_k8s_status" "t" { depends_on = [orbstack_k8s_config.t] }`
	}
	globalsPreCheck(t)
	preserveKubeconfig(t) // registered first, so restored last
	preserveGlobals(t)
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: cfg(true),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("orbstack_k8s_config.t", "status", "running"),
					resource.TestCheckResourceAttr("data.orbstack_k8s_status.t", "status", "running"),
					resource.TestCheckResourceAttr("data.orbstack_k8s_status.t", "nodes.0", "orbstack"),
					resource.TestMatchResourceAttr("data.orbstack_k8s_status.t", "version", regexp.MustCompile(`^v1\.\d+\.\d+`)),
					orbSetting(t, "k8s.enable", "true"),
				),
			},
			{
				Config: cfg(false),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("orbstack_k8s_config.t", "status", "disabled"),
					resource.TestCheckResourceAttr("data.orbstack_k8s_status.t", "nodes.#", "0"),
					orbSetting(t, "k8s.enable", "false"),
				),
			},
		},
	})
}

// TestAccGlobals_newSettings sets every OrbStack 2.3 setting without
// restarting OrbStack, then checks that nothing is left to change.
func TestAccGlobals_newSettings(t *testing.T) {
	globalsPreCheck(t)
	preserveGlobals(t)
	cfg := `
resource "orbstack_config" "t" {
  wait_for_container_stop = true
  data_discard            = "async"
  allow_data_backup       = true
  hide_shared_volume      = true
  restart                 = false
}
resource "orbstack_machine_config" "t" {
  image_cache_size_mib = 4096
  separate_dock_icons  = true
  x11                  = "satellite"
  restart              = false
}
resource "orbstack_k8s_config" "t" {
  enabled               = false
  kubeconfig_use_domain = true
  tls_san               = "a.example.com, b.example.com"
  restart               = false
}
resource "orbstack_network_config" "t" {
  expose_domains_to_lan = false
  https                 = false
  https_redirect        = true
  proxy_exclude         = "a.example.com,b.example.com"
  proxy_pac_url         = "https://example.com/proxy.pac"
  restart               = false
}`
	proxy := func(p string) string {
		return `resource "orbstack_network_config" "t" {
  proxy   = "` + p + `"
  restart = false
}`
	}
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: cfg,
				Check: resource.ComposeAggregateTestCheckFunc(
					orbSetting(t, "data.discard", "async"),
					orbSetting(t, "machines.x11", "satellite"),
					orbSetting(t, "k8s.tls_san", "a.example.com, b.example.com"),
					orbSetting(t, "network.proxy.pac_url", "https://example.com/proxy.pac"),
					resource.TestCheckResourceAttr("orbstack_network_config.t", "proxy", "auto"),
				),
			},
			{Config: cfg, PlanOnly: true},
			// An explicit proxy replaces the PAC file.
			{Config: proxy("http://127.0.0.1:3128"), Check: orbSetting(t, "network_proxy", "http://127.0.0.1:3128")},
			{Config: proxy("auto"), Check: orbSetting(t, "network_proxy", "auto")},
		},
	})
}

func TestAccGlobals_validation(t *testing.T) {
	for desc, c := range map[string]struct{ body, err string }{
		"bad subnet": {`resource "orbstack_network_config" "t" { ipv4_subnet = "10.0.0.1" }`, `not an IPv4 CIDR`},
		"zero cpu":   {`resource "orbstack_config" "t" { cpu = 0 }`, `must be at least 1`},
		"pac proxy":  {`resource "orbstack_network_config" "t" { proxy = "pac:https://x/p.pac" }`, `use proxy_pac_url`},
		"pac and proxy": {`resource "orbstack_network_config" "t" {
  proxy         = "none"
  proxy_pac_url = "https://x/p.pac"
}`, `conflicts with proxy`},
	} {
		t.Run(desc, func(t *testing.T) {
			resource.Test(t, resource.TestCase{
				PreCheck:                 func() { testAccPreCheck(t) },
				ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
				Steps:                    []resource.TestStep{{Config: c.body, PlanOnly: true, ExpectError: regexp.MustCompile(c.err)}},
			})
		})
	}
}

func orbSetting(t *testing.T, key, want string) resource.TestCheckFunc {
	return func(*terraform.State) error {
		if got := orbConfigT(t)[key]; got != want {
			return fmt.Errorf("orb config %s = %q, want %q", key, got, want)
		}
		return nil
	}
}

func sameSettings(before, after map[string]string) error {
	for k, v := range before {
		if !strings.HasPrefix(k, "machine.") && after[k] != v {
			return fmt.Errorf("setting %s changed: %q -> %q", k, v, after[k])
		}
	}
	return nil
}

func minus1(s string) string {
	n, _ := strconv.Atoi(s)
	if n <= 1 {
		return s
	}
	return strconv.Itoa(n - 1)
}

// dockerCPUs checks the CPUs the Docker engine sees, i.e. that a restart
// applied the cpu setting.
func dockerCPUs(want string) error {
	docker := filepath.Join(orbHome(), "bin", "docker")
	out, err := exec.Command(docker, "info", "--format", "{{.NCPU}}").Output()
	if err != nil {
		return fmt.Errorf("docker info: %v", err)
	}
	if got := strings.TrimSpace(string(out)); got != want {
		return fmt.Errorf("docker sees %s CPUs, want %s (restart not applied)", got, want)
	}
	return nil
}
