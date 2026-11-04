// Package inventory loads the lab inventory that every other component reads.
//
// The inventory is the source of truth for device identity: a rollout names its
// targets and the driver resolves them here. Nothing may invent a device or an
// address, so a name that is not in the file is a validation failure, not a
// fallback.
package inventory

import (
	"fmt"
	"os"

	"gopkg.in/yaml.v3"
)

// Peer is one BGP neighbor of a node.
type Peer struct {
	Address string `yaml:"address"`
	ASN     int    `yaml:"asn"`
}

// Node is one manageable device.
type Node struct {
	Name      string `yaml:"name"`
	Container string `yaml:"container"`
	ASN       int    `yaml:"asn"`
	RouterID  string `yaml:"router_id"`
	Peers     []Peer `yaml:"peers"`
	Role      string `yaml:"role"`
}

// Fabric is the whole file.
type Fabric struct {
	Name       string `yaml:"fabric"`
	Provider   string `yaml:"provider"`
	Management string `yaml:"management"`
	Nodes      []Node `yaml:"nodes"`
}

// Load reads and validates a fabric inventory.
func Load(path string) (*Fabric, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read inventory %s: %w", path, err)
	}
	var f Fabric
	if err := yaml.Unmarshal(raw, &f); err != nil {
		return nil, fmt.Errorf("parse inventory %s: %w", path, err)
	}
	if f.Name == "" {
		return nil, fmt.Errorf("inventory %s: no fabric name", path)
	}
	if len(f.Nodes) == 0 {
		return nil, fmt.Errorf("inventory %s: no nodes defined", path)
	}
	seen := map[string]bool{}
	for _, n := range f.Nodes {
		if n.Name == "" {
			return nil, fmt.Errorf("inventory %s: a node has no name", path)
		}
		if seen[n.Name] {
			return nil, fmt.Errorf("inventory %s: duplicate node %q", path, n.Name)
		}
		seen[n.Name] = true
		if n.Container == "" {
			return nil, fmt.Errorf("inventory %s: node %q has no container (management endpoint)", path, n.Name)
		}
	}
	return &f, nil
}

// Node returns a node by name.
func (f *Fabric) Node(name string) (Node, bool) {
	for _, n := range f.Nodes {
		if n.Name == name {
			return n, true
		}
	}
	return Node{}, false
}

// NodeNames returns the node names in inventory order, which is the order a
// staged rollout walks them in. Map iteration would make rollouts
// non-deterministic and uncomparable between runs.
func (f *Fabric) NodeNames() []string {
	out := make([]string, 0, len(f.Nodes))
	for _, n := range f.Nodes {
		out = append(out, n.Name)
	}
	return out
}
