package deploy

import (
	"strings"
	"testing"

	"github.com/juansanjose/virtual-datacenter/internal/inventory"
)

func TestChangeFromManifestRejectsUnknownDevice(t *testing.T) {
	_, path, _ := fixtureRepo(t)
	_, _, err := ChangeFromManifest(path, &inventory.Fabric{})
	if err == nil || !strings.Contains(err.Error(), "absent from the inventory") {
		t.Fatalf("expected unknown device refusal, got %v", err)
	}
}
