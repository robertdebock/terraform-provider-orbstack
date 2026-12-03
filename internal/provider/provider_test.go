package provider

import (
	"encoding/json"
	"fmt"
	"os/exec"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/providerserver"
	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	"github.com/hashicorp/terraform-plugin-testing/helper/acctest"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
)

// Acceptance tests create real OrbStack machines whose names start with
// this prefix. The sweeper (go test ./internal/provider -sweep=local)
// deletes leftovers.
const testPrefix = "pb-tfacc-"

var testAccProtoV6ProviderFactories = map[string]func() (tfprotov6.ProviderServer, error){
	"orbstack": providerserver.NewProtocol6WithError(New("test")()),
}

func TestMain(m *testing.M) {
	resource.TestMain(m)
}

func init() {
	resource.AddTestSweepers("orbstack_machine", &resource.Sweeper{
		Name: "orbstack_machine",
		F: func(_ string) error {
			for _, name := range orbMachineNames(nil) {
				if strings.HasPrefix(name, testPrefix) {
					if out, err := exec.Command("orb", "delete", "--force", name).CombinedOutput(); err != nil {
						return fmt.Errorf("delete %s: %v: %s", name, err, out)
					}
				}
			}
			return nil
		},
	})
}

func testAccPreCheck(t *testing.T) {
	t.Helper()
	if _, err := exec.LookPath("orb"); err != nil {
		t.Fatal("orb CLI not found in PATH; acceptance tests need OrbStack")
	}
}

func randName(suffix string) string {
	return testPrefix + suffix + "-" + acctest.RandString(5)
}

// orbMachineNames lists all machine names.
func orbMachineNames(t *testing.T) []string {
	out, err := exec.Command("orb", "list", "-f", "json").Output()
	if err != nil {
		if t != nil {
			t.Fatalf("orb list: %v", err)
		}
		return nil
	}
	var recs []orbRecord
	if err := json.Unmarshal(out, &recs); err != nil {
		if t != nil {
			t.Fatalf("parse orb list: %v", err)
		}
		return nil
	}
	names := make([]string, 0, len(recs))
	for _, r := range recs {
		names = append(names, r.Name)
	}
	return names
}

// orbInfoT returns orb info for a machine, failing the test on error.
func orbInfoT(name string) (*orbInfo, error) {
	out, err := exec.Command("orb", "info", "-f", "json", name).CombinedOutput()
	if err != nil {
		return nil, fmt.Errorf("orb info %s: %v: %s", name, err, out)
	}
	return parseInfo(string(out))
}

// orbRun runs a command in a machine and returns trimmed stdout.
func orbRun(name string, args ...string) (string, error) {
	out, err := exec.Command("orb", append([]string{"run", "-m", name}, args...)...).CombinedOutput()
	return strings.TrimSpace(string(out)), err
}

// testAccCheckMachinesDestroyed verifies that no machine from state still exists.
func testAccCheckMachinesDestroyed(s *terraform.State) error {
	for _, rs := range s.RootModule().Resources {
		if rs.Type != "orbstack_machine" {
			continue
		}
		if _, err := orbInfoT(rs.Primary.ID); err == nil {
			return fmt.Errorf("machine %s (%s) still exists", rs.Primary.Attributes["name"], rs.Primary.ID)
		}
	}
	return nil
}

// deleteMachineOutsideTerraform simulates someone running `orb delete`.
func deleteMachineOutsideTerraform(t *testing.T, name string) {
	t.Helper()
	if out, err := exec.Command("orb", "delete", "--force", name).CombinedOutput(); err != nil {
		t.Fatalf("orb delete %s: %v: %s", name, err, out)
	}
}

func cleanupMachine(t *testing.T, name string) {
	t.Cleanup(func() { _ = exec.Command("orb", "delete", "--force", name).Run() })
}
